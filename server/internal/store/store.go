// Package store lưu dữ liệu vào SQLite (driver thuần Go, không cần CGO).
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"chatapp/shared/protocol"

	_ "modernc.org/sqlite"
)

var (
	ErrNotFound = errors.New("not found")
	ErrExists   = errors.New("already exists")
)

const GeneralChannel = "general"

type Store struct {
	db *sql.DB
}

// Open mở (hoặc tạo) database và chạy migration.
func Open(path string) (*Store, error) {
	dsn := "file:" + path + "?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// SQLite chỉ có một writer; giới hạn kết nối để tránh SQLITE_BUSY.
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

var migrations = []string{
	`CREATE TABLE users (
		id            INTEGER PRIMARY KEY,
		username      TEXT NOT NULL UNIQUE COLLATE NOCASE,
		display_name  TEXT NOT NULL,
		password_hash TEXT NOT NULL,
		created_at    INTEGER NOT NULL
	);
	CREATE TABLE sessions (
		token_hash TEXT PRIMARY KEY,
		user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		expires_at INTEGER NOT NULL
	);
	CREATE TABLE channels (
		id         INTEGER PRIMARY KEY,
		type       TEXT NOT NULL,
		name       TEXT NOT NULL DEFAULT '',
		dm_key     TEXT UNIQUE,
		created_at INTEGER NOT NULL
	);
	CREATE UNIQUE INDEX channels_group_name ON channels(name COLLATE NOCASE) WHERE type = 'group';
	CREATE TABLE channel_members (
		channel_id INTEGER NOT NULL REFERENCES channels(id) ON DELETE CASCADE,
		user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		PRIMARY KEY (channel_id, user_id)
	);
	CREATE TABLE messages (
		id         INTEGER PRIMARY KEY,
		channel_id INTEGER NOT NULL REFERENCES channels(id) ON DELETE CASCADE,
		sender_id  INTEGER NOT NULL REFERENCES users(id),
		text       TEXT NOT NULL,
		created_at INTEGER NOT NULL
	);
	CREATE INDEX messages_channel ON messages(channel_id, id);
	CREATE TABLE attachments (
		id          INTEGER PRIMARY KEY,
		uploader_id INTEGER NOT NULL REFERENCES users(id),
		message_id  INTEGER REFERENCES messages(id) ON DELETE SET NULL,
		name        TEXT NOT NULL,
		size        INTEGER NOT NULL,
		mime        TEXT NOT NULL,
		path        TEXT NOT NULL,
		created_at  INTEGER NOT NULL
	);
	CREATE INDEX attachments_message ON attachments(message_id);
	INSERT INTO channels(type, name, created_at) VALUES ('group', 'general', strftime('%s','now'));`,
}

func (s *Store) migrate() error {
	if _, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS schema_version (v INTEGER NOT NULL)`); err != nil {
		return err
	}
	var v int
	if err := s.db.QueryRow(`SELECT COALESCE(MAX(v), 0) FROM schema_version`).Scan(&v); err != nil {
		return err
	}
	for i := v; i < len(migrations); i++ {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_version(v) VALUES (?)`, i+1); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

func isUnique(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE")
}

// ---------- users ----------

// CreateUser tạo người dùng và thêm vào mọi kênh nhóm hiện có
// (công ty nhỏ: kênh nhóm mặc định công khai).
func (s *Store) CreateUser(ctx context.Context, username, displayName, passwordHash string) (protocol.User, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return protocol.User{}, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx,
		`INSERT INTO users(username, display_name, password_hash, created_at) VALUES (?, ?, ?, ?)`,
		username, displayName, passwordHash, time.Now().Unix())
	if err != nil {
		if isUnique(err) {
			return protocol.User{}, ErrExists
		}
		return protocol.User{}, err
	}
	id, _ := res.LastInsertId()
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO channel_members(channel_id, user_id) SELECT id, ? FROM channels WHERE type = 'group'`, id); err != nil {
		return protocol.User{}, err
	}
	if err := tx.Commit(); err != nil {
		return protocol.User{}, err
	}
	return protocol.User{ID: id, Username: username, DisplayName: displayName}, nil
}

// UserCredentials trả về user và mật khẩu đã băm theo username.
func (s *Store) UserCredentials(ctx context.Context, username string) (protocol.User, string, error) {
	var u protocol.User
	var hash string
	err := s.db.QueryRowContext(ctx,
		`SELECT id, username, display_name, password_hash FROM users WHERE username = ?`, username).
		Scan(&u.ID, &u.Username, &u.DisplayName, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return u, "", ErrNotFound
	}
	return u, hash, err
}

// SetPassword đổi mật khẩu và hủy mọi phiên đăng nhập cũ của user.
func (s *Store) SetPassword(ctx context.Context, username, passwordHash string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE users SET password_hash = ? WHERE username = ?`, passwordHash, username)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM sessions WHERE user_id = (SELECT id FROM users WHERE username = ?)`, username); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) User(ctx context.Context, id int64) (protocol.User, error) {
	var u protocol.User
	err := s.db.QueryRowContext(ctx, `SELECT id, username, display_name FROM users WHERE id = ?`, id).
		Scan(&u.ID, &u.Username, &u.DisplayName)
	if errors.Is(err, sql.ErrNoRows) {
		return u, ErrNotFound
	}
	return u, err
}

func (s *Store) Users(ctx context.Context) ([]protocol.User, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, username, display_name FROM users ORDER BY display_name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []protocol.User{}
	for rows.Next() {
		var u protocol.User
		if err := rows.Scan(&u.ID, &u.Username, &u.DisplayName); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// ---------- sessions ----------

func (s *Store) CreateSession(ctx context.Context, tokenHash string, userID int64, expires time.Time) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO sessions(token_hash, user_id, expires_at) VALUES (?, ?, ?)`,
		tokenHash, userID, expires.Unix())
	return err
}

// SessionUser trả về user của phiên còn hạn.
func (s *Store) SessionUser(ctx context.Context, tokenHash string) (protocol.User, error) {
	var u protocol.User
	err := s.db.QueryRowContext(ctx,
		`SELECT u.id, u.username, u.display_name FROM sessions s JOIN users u ON u.id = s.user_id
		 WHERE s.token_hash = ? AND s.expires_at > ?`, tokenHash, time.Now().Unix()).
		Scan(&u.ID, &u.Username, &u.DisplayName)
	if errors.Is(err, sql.ErrNoRows) {
		return u, ErrNotFound
	}
	return u, err
}

func (s *Store) DeleteSession(ctx context.Context, tokenHash string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, tokenHash)
	return err
}

func (s *Store) PurgeExpiredSessions(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ?`, time.Now().Unix())
	return err
}

// ---------- channels ----------

// Channels trả về các kênh mà user là thành viên.
func (s *Store) Channels(ctx context.Context, userID int64) ([]protocol.Channel, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT c.id, c.type, c.name,
		        COALESCE((SELECT m2.user_id FROM channel_members m2
		                  WHERE m2.channel_id = c.id AND m2.user_id != ? LIMIT 1), ?)
		 FROM channels c JOIN channel_members m ON m.channel_id = c.id AND m.user_id = ?
		 ORDER BY c.type DESC, c.name COLLATE NOCASE, c.id`, userID, userID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []protocol.Channel{}
	for rows.Next() {
		var c protocol.Channel
		var peer int64
		if err := rows.Scan(&c.ID, &c.Type, &c.Name, &peer); err != nil {
			return nil, err
		}
		if c.Type == protocol.ChannelDM {
			c.PeerID = peer // DM với chính mình: peer = mình
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// CreateGroupChannel tạo kênh nhóm và thêm toàn bộ người dùng hiện có.
func (s *Store) CreateGroupChannel(ctx context.Context, name string) (protocol.Channel, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return protocol.Channel{}, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `INSERT INTO channels(type, name, created_at) VALUES ('group', ?, ?)`,
		name, time.Now().Unix())
	if err != nil {
		if isUnique(err) {
			return protocol.Channel{}, ErrExists
		}
		return protocol.Channel{}, err
	}
	id, _ := res.LastInsertId()
	if _, err := tx.ExecContext(ctx, `INSERT INTO channel_members(channel_id, user_id) SELECT ?, id FROM users`, id); err != nil {
		return protocol.Channel{}, err
	}
	return protocol.Channel{ID: id, Type: protocol.ChannelGroup, Name: name}, tx.Commit()
}

func dmKey(a, b int64) string {
	if a > b {
		a, b = b, a
	}
	return fmt.Sprintf("%d:%d", a, b)
}

// GetOrCreateDM trả về kênh DM giữa hai user (PeerID tính theo userA);
// created=true nếu vừa tạo.
func (s *Store) GetOrCreateDM(ctx context.Context, userA, userB int64) (ch protocol.Channel, created bool, err error) {
	key := dmKey(userA, userB)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ch, false, err
	}
	defer tx.Rollback()
	var id int64
	err = tx.QueryRowContext(ctx, `SELECT id FROM channels WHERE dm_key = ?`, key).Scan(&id)
	switch {
	case err == nil:
	case errors.Is(err, sql.ErrNoRows):
		res, err := tx.ExecContext(ctx, `INSERT INTO channels(type, dm_key, created_at) VALUES ('dm', ?, ?)`,
			key, time.Now().Unix())
		if err != nil {
			return ch, false, err
		}
		id, _ = res.LastInsertId()
		members := []int64{userA}
		if userB != userA {
			members = append(members, userB)
		}
		for _, uid := range members {
			if _, err := tx.ExecContext(ctx, `INSERT INTO channel_members(channel_id, user_id) VALUES (?, ?)`, id, uid); err != nil {
				return ch, false, err
			}
		}
		created = true
	default:
		return ch, false, err
	}
	return protocol.Channel{ID: id, Type: protocol.ChannelDM, PeerID: userB}, created, tx.Commit()
}

func (s *Store) IsMember(ctx context.Context, channelID, userID int64) (bool, error) {
	var one int
	err := s.db.QueryRowContext(ctx, `SELECT 1 FROM channel_members WHERE channel_id = ? AND user_id = ?`,
		channelID, userID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func (s *Store) ChannelMembers(ctx context.Context, channelID int64) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT user_id FROM channel_members WHERE channel_id = ?`, channelID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// ---------- messages ----------

// ErrBadAttachment: file đính kèm không tồn tại, không phải của người gửi,
// hoặc đã gắn vào tin khác.
var ErrBadAttachment = errors.New("file đính kèm không hợp lệ")

// CreateMessage lưu tin nhắn và gắn các file đính kèm.
func (s *Store) CreateMessage(ctx context.Context, channelID, senderID int64, text string, attachmentIDs []int64) (protocol.Message, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return protocol.Message{}, err
	}
	defer tx.Rollback()
	now := time.Now().UnixMilli()
	res, err := tx.ExecContext(ctx, `INSERT INTO messages(channel_id, sender_id, text, created_at) VALUES (?, ?, ?, ?)`,
		channelID, senderID, text, now)
	if err != nil {
		return protocol.Message{}, err
	}
	id, _ := res.LastInsertId()
	msg := protocol.Message{ID: id, ChannelID: channelID, SenderID: senderID, Text: text,
		CreatedAt: time.UnixMilli(now).UTC(), Attachments: []protocol.Attachment{}}
	for _, aid := range attachmentIDs {
		res, err := tx.ExecContext(ctx,
			`UPDATE attachments SET message_id = ? WHERE id = ? AND uploader_id = ? AND message_id IS NULL`,
			id, aid, senderID)
		if err != nil {
			return protocol.Message{}, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return protocol.Message{}, ErrBadAttachment
		}
		var a protocol.Attachment
		if err := tx.QueryRowContext(ctx, `SELECT id, name, size, mime FROM attachments WHERE id = ?`, aid).
			Scan(&a.ID, &a.Name, &a.Size, &a.Mime); err != nil {
			return protocol.Message{}, err
		}
		a.IsImage = protocol.IsImage(a.Name)
		msg.Attachments = append(msg.Attachments, a)
	}
	return msg, tx.Commit()
}

// Messages trả về tối đa limit tin nhắn có id < before (before<=0: mới nhất),
// sắp xếp từ cũ tới mới.
func (s *Store) Messages(ctx context.Context, channelID, before int64, limit int) ([]protocol.Message, error) {
	if before <= 0 {
		before = 1 << 62
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, sender_id, text, created_at FROM messages
		 WHERE channel_id = ? AND id < ? ORDER BY id DESC LIMIT ?`, channelID, before, limit)
	if err != nil {
		return nil, err
	}
	msgs := []protocol.Message{}
	for rows.Next() {
		m := protocol.Message{ChannelID: channelID, Attachments: []protocol.Attachment{}}
		var ts int64
		if err := rows.Scan(&m.ID, &m.SenderID, &m.Text, &ts); err != nil {
			rows.Close()
			return nil, err
		}
		m.CreatedAt = time.UnixMilli(ts).UTC()
		msgs = append(msgs, m)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(msgs) == 0 {
		return msgs, nil
	}
	// đảo thành cũ -> mới
	for i, j := 0, len(msgs)-1; i < j; i, j = i+1, j-1 {
		msgs[i], msgs[j] = msgs[j], msgs[i]
	}
	index := make(map[int64]int, len(msgs))
	args := make([]any, len(msgs))
	ph := make([]string, len(msgs))
	for i, m := range msgs {
		index[m.ID] = i
		args[i] = m.ID
		ph[i] = "?"
	}
	arows, err := s.db.QueryContext(ctx,
		`SELECT id, message_id, name, size, mime FROM attachments
		 WHERE message_id IN (`+strings.Join(ph, ",")+`) ORDER BY id`, args...)
	if err != nil {
		return nil, err
	}
	defer arows.Close()
	for arows.Next() {
		var a protocol.Attachment
		var mid int64
		if err := arows.Scan(&a.ID, &mid, &a.Name, &a.Size, &a.Mime); err != nil {
			return nil, err
		}
		a.IsImage = protocol.IsImage(a.Name)
		i := index[mid]
		msgs[i].Attachments = append(msgs[i].Attachments, a)
	}
	return msgs, arows.Err()
}

// ---------- attachments ----------

func (s *Store) CreateAttachment(ctx context.Context, uploaderID int64, name string, size int64, mime, path string) (protocol.Attachment, error) {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO attachments(uploader_id, name, size, mime, path, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		uploaderID, name, size, mime, path, time.Now().Unix())
	if err != nil {
		return protocol.Attachment{}, err
	}
	id, _ := res.LastInsertId()
	return protocol.Attachment{ID: id, Name: name, Size: size, Mime: mime, IsImage: protocol.IsImage(name)}, nil
}

// AttachmentFile chứa thông tin cần để phục vụ tải file.
type AttachmentFile struct {
	protocol.Attachment
	Path       string // đường dẫn tương đối trong thư mục uploads
	UploaderID int64
	ChannelID  int64 // 0 nếu chưa gắn vào tin nhắn
}

func (s *Store) AttachmentFile(ctx context.Context, id int64) (AttachmentFile, error) {
	var f AttachmentFile
	err := s.db.QueryRowContext(ctx,
		`SELECT a.id, a.name, a.size, a.mime, a.path, a.uploader_id, COALESCE(m.channel_id, 0)
		 FROM attachments a LEFT JOIN messages m ON m.id = a.message_id WHERE a.id = ?`, id).
		Scan(&f.ID, &f.Name, &f.Size, &f.Mime, &f.Path, &f.UploaderID, &f.ChannelID)
	if errors.Is(err, sql.ErrNoRows) {
		return f, ErrNotFound
	}
	f.IsImage = protocol.IsImage(f.Name)
	return f, err
}
