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
	db   *sql.DB
	path string
}

// Open mở (hoặc tạo) database và chạy migration.
func Open(path string) (*Store, error) {
	s := &Store{path: path}
	if err := s.open(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) open() error {
	dsn := "file:" + s.path + "?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return err
	}
	// SQLite chỉ có một writer; giới hạn kết nối để tránh SQLITE_BUSY.
	db.SetMaxOpenConns(1)
	s.db = db
	if err := s.migrate(); err != nil {
		db.Close()
		return fmt.Errorf("migrate: %w", err)
	}
	return nil
}

func (s *Store) Close() error { return s.db.Close() }

// Reopen mở lại database sau khi file bị thay (phục hồi bản sao lưu). Người gọi phải
// bảo đảm không còn truy vấn nào đang chạy và đã gọi Close trước đó.
func (s *Store) Reopen() error { return s.open() }

// SchemaVersion là số migration đã chạy.
func (s *Store) SchemaVersion(ctx context.Context) (int, error) {
	var v int
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(v), 0) FROM schema_version`).Scan(&v)
	return v, err
}

// LatestSchema là phiên bản schema mà bản server này tạo ra.
func LatestSchema() int { return len(migrations) }

// BackupTo ghi bản chụp nhất quán của database ra file dst (chưa tồn tại).
func (s *Store) BackupTo(ctx context.Context, dst string) error {
	_, err := s.db.ExecContext(ctx, `VACUUM INTO ?`, dst)
	return err
}

// CheckIntegrity chạy PRAGMA integrity_check.
func (s *Store) CheckIntegrity(ctx context.Context) error {
	var res string
	if err := s.db.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&res); err != nil {
		return err
	}
	if res != "ok" {
		return fmt.Errorf("database lỗi: %s", res)
	}
	return nil
}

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

	// 2: quản trị, duyệt tài khoản, đặt lại mật khẩu, nhóm có thành viên riêng.
	// Tài khoản cũ giữ trạng thái active; kênh nhóm cũ có created_by NULL (chỉ quản trị quản lý).
	`ALTER TABLE users ADD COLUMN is_admin INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE users ADD COLUMN status TEXT NOT NULL DEFAULT 'active';
	ALTER TABLE users ADD COLUMN must_change_password INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE users ADD COLUMN reset_requested_at INTEGER;
	ALTER TABLE channels ADD COLUMN created_by INTEGER REFERENCES users(id);`,

	// 3: kênh mặc định đổi tên được, ảnh đại diện, xoá tin nhắn.
	`ALTER TABLE channels ADD COLUMN is_default INTEGER NOT NULL DEFAULT 0;
	UPDATE channels SET is_default = 1 WHERE type = 'group' AND name = 'general';
	ALTER TABLE users ADD COLUMN avatar_path TEXT;
	ALTER TABLE users ADD COLUMN avatar_ver INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE messages ADD COLUMN deleted_at INTEGER;`,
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

// userCols là các cột dùng cho protocol.User (alias bảng users = u).
const userCols = `u.id, u.username, u.display_name, u.is_admin, u.must_change_password, u.status, u.avatar_ver`

func scanUser(sc interface{ Scan(...any) error }, u *protocol.User, status *string) error {
	var admin, mustChange int
	var st string
	if err := sc.Scan(&u.ID, &u.Username, &u.DisplayName, &admin, &mustChange, &st, &u.AvatarVer); err != nil {
		return err
	}
	u.IsAdmin = admin != 0
	u.MustChangePassword = mustChange != 0
	u.Disabled = st == protocol.StatusDisabled
	if status != nil {
		*status = st
	}
	return nil
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// CreateUser tạo người dùng. Tài khoản active được thêm vào #general;
// tài khoản pending chưa vào kênh nào cho tới khi được duyệt.
func (s *Store) CreateUser(ctx context.Context, username, displayName, passwordHash, status string, isAdmin bool) (protocol.User, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return protocol.User{}, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx,
		`INSERT INTO users(username, display_name, password_hash, created_at, status, is_admin) VALUES (?, ?, ?, ?, ?, ?)`,
		username, displayName, passwordHash, time.Now().Unix(), status, b2i(isAdmin))
	if err != nil {
		if isUnique(err) {
			return protocol.User{}, ErrExists
		}
		return protocol.User{}, err
	}
	id, _ := res.LastInsertId()
	if status == protocol.StatusActive {
		if err := joinGeneral(ctx, tx, id); err != nil {
			return protocol.User{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return protocol.User{}, err
	}
	return protocol.User{ID: id, Username: username, DisplayName: displayName, IsAdmin: isAdmin}, nil
}

func joinGeneral(ctx context.Context, tx *sql.Tx, userID int64) error {
	_, err := tx.ExecContext(ctx,
		`INSERT OR IGNORE INTO channel_members(channel_id, user_id)
		 SELECT id, ? FROM channels WHERE type = 'group' AND is_default = 1`, userID)
	return err
}

// GeneralID trả về id của kênh #general.
func (s *Store) GeneralID(ctx context.Context) (int64, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, `SELECT id FROM channels WHERE type = 'group' AND is_default = 1 ORDER BY id LIMIT 1`).Scan(&id)
	return id, err
}

// UserCredentials trả về user, trạng thái và mật khẩu đã băm theo username.
func (s *Store) UserCredentials(ctx context.Context, username string) (protocol.User, string, string, error) {
	var u protocol.User
	var status, hash string
	row := s.db.QueryRowContext(ctx, `SELECT `+userCols+`, u.password_hash FROM users u WHERE u.username = ?`, username)
	var admin, mustChange int
	err := row.Scan(&u.ID, &u.Username, &u.DisplayName, &admin, &mustChange, &status, &u.AvatarVer, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return u, "", "", ErrNotFound
	}
	u.IsAdmin, u.MustChangePassword = admin != 0, mustChange != 0
	return u, status, hash, err
}

// PasswordHash trả về mật khẩu đã băm của user.
func (s *Store) PasswordHash(ctx context.Context, userID int64) (string, error) {
	var h string
	err := s.db.QueryRowContext(ctx, `SELECT password_hash FROM users WHERE id = ?`, userID).Scan(&h)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return h, err
}

// SetPassword đổi mật khẩu theo username và hủy mọi phiên đăng nhập cũ (dùng cho CLI).
func (s *Store) SetPassword(ctx context.Context, username, passwordHash string) error {
	var id int64
	err := s.db.QueryRowContext(ctx, `SELECT id FROM users WHERE username = ?`, username).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	return s.UpdatePassword(ctx, id, passwordHash, false, "")
}

// RequirePasswordChange bắt user đổi mật khẩu ở lần đăng nhập tới
// (dùng cho tài khoản tạo từ CSV, vì mật khẩu trong file là mật khẩu tạm).
func (s *Store) RequirePasswordChange(ctx context.Context, userID int64) error {
	res, err := s.db.ExecContext(ctx, `UPDATE users SET must_change_password = 1 WHERE id = ?`, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// UpdatePassword đặt mật khẩu mới cho user.
//   - mustChange: bắt đổi mật khẩu ở lần đăng nhập tới (mật khẩu tạm do quản trị đặt).
//   - keepSession: hash token của phiên được giữ lại ("" = hủy mọi phiên).
//
// Yêu cầu đặt lại mật khẩu (nếu có) được xoá.
func (s *Store) UpdatePassword(ctx context.Context, userID int64, passwordHash string, mustChange bool, keepSession string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx,
		`UPDATE users SET password_hash = ?, must_change_password = ?, reset_requested_at = NULL WHERE id = ?`,
		passwordHash, b2i(mustChange), userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ? AND token_hash != ?`, userID, keepSession); err != nil {
		return err
	}
	return tx.Commit()
}

// RequestReset ghi nhận yêu cầu đặt lại mật khẩu của một tài khoản active.
// Trả về false nếu username không tồn tại hoặc không active.
func (s *Store) RequestReset(ctx context.Context, username string) (bool, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE users SET reset_requested_at = ? WHERE username = ? AND status = ?`,
		time.Now().Unix(), username, protocol.StatusActive)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *Store) User(ctx context.Context, id int64) (protocol.User, error) {
	var u protocol.User
	err := scanUser(s.db.QueryRowContext(ctx, `SELECT `+userCols+` FROM users u WHERE u.id = ?`, id), &u, nil)
	if errors.Is(err, sql.ErrNoRows) {
		return u, ErrNotFound
	}
	return u, err
}

// UserStatus trả về trạng thái tài khoản.
func (s *Store) UserStatus(ctx context.Context, id int64) (string, error) {
	var st string
	err := s.db.QueryRowContext(ctx, `SELECT status FROM users WHERE id = ?`, id).Scan(&st)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return st, err
}

// Users trả về tài khoản active và disabled (không gồm tài khoản chờ duyệt).
func (s *Store) Users(ctx context.Context) ([]protocol.User, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+userCols+` FROM users u WHERE u.status != ? ORDER BY u.display_name COLLATE NOCASE`, protocol.StatusPending)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []protocol.User{}
	for rows.Next() {
		var u protocol.User
		if err := scanUser(rows, &u, nil); err != nil {
			return nil, err
		}
		u.MustChangePassword = false // chỉ người đó cần biết
		out = append(out, u)
	}
	return out, rows.Err()
}

// AdminUsers trả về mọi tài khoản cho trang quản trị.
func (s *Store) AdminUsers(ctx context.Context) ([]protocol.AdminUser, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+userCols+`, u.reset_requested_at IS NOT NULL, u.created_at FROM users u
		 ORDER BY u.status = 'pending' DESC, u.display_name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []protocol.AdminUser{}
	for rows.Next() {
		var a protocol.AdminUser
		var admin, mustChange, reset int
		var created int64
		if err := rows.Scan(&a.ID, &a.Username, &a.DisplayName, &admin, &mustChange, &a.Status, &a.AvatarVer, &reset, &created); err != nil {
			return nil, err
		}
		a.IsAdmin, a.MustChangePassword, a.ResetRequested = admin != 0, mustChange != 0, reset != 0
		a.Disabled = a.Status == protocol.StatusDisabled
		a.CreatedAt = time.Unix(created, 0).UTC()
		out = append(out, a)
	}
	return out, rows.Err()
}

// AdminPending đếm tài khoản chờ duyệt và yêu cầu đặt lại mật khẩu.
func (s *Store) AdminPending(ctx context.Context) (protocol.AdminPending, error) {
	var p protocol.AdminPending
	err := s.db.QueryRowContext(ctx,
		`SELECT COALESCE(SUM(status = 'pending'), 0),
		        COALESCE(SUM(status = 'active' AND reset_requested_at IS NOT NULL), 0) FROM users`).
		Scan(&p.PendingUsers, &p.ResetRequests)
	return p, err
}

// AdminIDs trả về id các quản trị đang hoạt động.
func (s *Store) AdminIDs(ctx context.Context) ([]int64, error) {
	return s.ids(ctx, `SELECT id FROM users WHERE is_admin = 1 AND status = ?`, protocol.StatusActive)
}

// CountAdmins đếm quản trị đang hoạt động.
func (s *Store) CountAdmins(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE is_admin = 1 AND status = ?`, protocol.StatusActive).Scan(&n)
	return n, err
}

// SetAdmin cấp hoặc bỏ quyền quản trị theo username.
func (s *Store) SetAdmin(ctx context.Context, username string, admin bool) error {
	res, err := s.db.ExecContext(ctx, `UPDATE users SET is_admin = ? WHERE username = ?`, b2i(admin), username)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ErrNotPending: tài khoản không ở trạng thái chờ duyệt.
var ErrNotPending = errors.New("tài khoản không ở trạng thái chờ duyệt")

// ApproveUser duyệt tài khoản chờ duyệt: chuyển sang active và thêm vào #general.
func (s *Store) ApproveUser(ctx context.Context, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE users SET status = ? WHERE id = ? AND status = ?`,
		protocol.StatusActive, id, protocol.StatusPending)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		// Đọc qua tx: DB chỉ có 1 kết nối, gọi s.db ở đây sẽ treo.
		var st string
		if err := tx.QueryRowContext(ctx, `SELECT status FROM users WHERE id = ?`, id).Scan(&st); errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return ErrNotPending
	}
	if err := joinGeneral(ctx, tx, id); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteUser: tài khoản chờ duyệt bị xoá hẳn (từ chối); tài khoản khác bị vô hiệu
// hoá (giữ lại để tin nhắn cũ còn tên người gửi), hủy phiên và rời mọi kênh.
// Trả về các kênh người đó vừa rời.
func (s *Store) DeleteUser(ctx context.Context, id int64) (removed bool, leftChannels []int64, err error) {
	status, err := s.UserStatus(ctx, id)
	if err != nil {
		return false, nil, err
	}
	if status == protocol.StatusPending {
		_, err := s.db.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, id)
		return true, nil, err
	}
	leftChannels, err = s.ids(ctx, `SELECT channel_id FROM channel_members m JOIN channels c ON c.id = m.channel_id
		WHERE m.user_id = ? AND c.type = 'group'`, id)
	if err != nil {
		return false, nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, nil, err
	}
	defer tx.Rollback()
	for _, q := range []string{
		`UPDATE users SET status = 'disabled', is_admin = 0, reset_requested_at = NULL WHERE id = ?`,
		`DELETE FROM sessions WHERE user_id = ?`,
		// Rời kênh nhóm; giữ thành viên DM để người kia vẫn đọc được lịch sử.
		`DELETE FROM channel_members WHERE user_id = ? AND channel_id IN (SELECT id FROM channels WHERE type = 'group')`,
	} {
		if _, err := tx.ExecContext(ctx, q, id); err != nil {
			return false, nil, err
		}
	}
	return false, leftChannels, tx.Commit()
}

func (s *Store) ids(ctx context.Context, q string, args ...any) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// ---------- sessions ----------

func (s *Store) CreateSession(ctx context.Context, tokenHash string, userID int64, expires time.Time) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO sessions(token_hash, user_id, expires_at) VALUES (?, ?, ?)`,
		tokenHash, userID, expires.Unix())
	return err
}

// SessionUser trả về user active của phiên còn hạn.
func (s *Store) SessionUser(ctx context.Context, tokenHash string) (protocol.User, error) {
	var u protocol.User
	var status string
	err := scanUser(s.db.QueryRowContext(ctx,
		`SELECT `+userCols+` FROM sessions s JOIN users u ON u.id = s.user_id
		 WHERE s.token_hash = ? AND s.expires_at > ?`, tokenHash, time.Now().Unix()), &u, &status)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && status != protocol.StatusActive) {
		return protocol.User{}, ErrNotFound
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

const channelCols = `c.id, c.type, c.name, COALESCE(c.created_by, 0),
	(SELECT COUNT(*) FROM channel_members mc WHERE mc.channel_id = c.id), c.is_default`

// Channels trả về các kênh mà user là thành viên.
func (s *Store) Channels(ctx context.Context, userID int64) ([]protocol.Channel, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+channelCols+`,
		        COALESCE((SELECT m2.user_id FROM channel_members m2
		                  WHERE m2.channel_id = c.id AND m2.user_id != ? LIMIT 1), ?)
		 FROM channels c JOIN channel_members m ON m.channel_id = c.id AND m.user_id = ?
		 ORDER BY c.type DESC, c.is_default DESC, c.name COLLATE NOCASE, c.id`, userID, userID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []protocol.Channel{}
	for rows.Next() {
		var c protocol.Channel
		var peer int64
		if err := rows.Scan(&c.ID, &c.Type, &c.Name, &c.CreatedBy, &c.MemberCount, &c.IsDefault, &peer); err != nil {
			return nil, err
		}
		if c.Type == protocol.ChannelDM {
			c.PeerID = peer // DM với chính mình: peer = mình
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// Channel trả về thông tin một kênh (PeerID không được điền).
func (s *Store) Channel(ctx context.Context, id int64) (protocol.Channel, error) {
	var c protocol.Channel
	err := s.db.QueryRowContext(ctx, `SELECT `+channelCols+` FROM channels c WHERE c.id = ?`, id).
		Scan(&c.ID, &c.Type, &c.Name, &c.CreatedBy, &c.MemberCount, &c.IsDefault)
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	return c, err
}

// RenameChannel đổi tên kênh nhóm; ErrExists nếu trùng tên nhóm khác.
func (s *Store) RenameChannel(ctx context.Context, id int64, name string) error {
	if taken, err := groupNameTaken(ctx, s.db, name, id); err != nil {
		return err
	} else if taken {
		return ErrExists
	}
	res, err := s.db.ExecContext(ctx, `UPDATE channels SET name = ? WHERE id = ? AND type = 'group'`, name, id)
	if isUnique(err) {
		return ErrExists
	}
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// groupNameTaken so tên không phân biệt hoa thường theo Unicode (COLLATE NOCASE của
// SQLite chỉ xử lý chữ ASCII, không nhận "Đ" = "đ").
func groupNameTaken(ctx context.Context, q querier, name string, exceptID int64) (bool, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, name FROM channels WHERE type = 'group'`)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var n string
		if err := rows.Scan(&id, &n); err != nil {
			return false, err
		}
		if id != exceptID && strings.EqualFold(n, name) {
			return true, nil
		}
	}
	return false, rows.Err()
}

// CreateGroupChannel tạo kênh nhóm gồm người tạo và các thành viên được chọn
// (chỉ thêm tài khoản active; id không hợp lệ bị bỏ qua).
func (s *Store) CreateGroupChannel(ctx context.Context, name string, creatorID int64, memberIDs []int64) (protocol.Channel, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return protocol.Channel{}, err
	}
	defer tx.Rollback()
	if taken, err := groupNameTaken(ctx, tx, name, 0); err != nil {
		return protocol.Channel{}, err
	} else if taken {
		return protocol.Channel{}, ErrExists
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO channels(type, name, created_at, created_by) VALUES ('group', ?, ?, ?)`,
		name, time.Now().Unix(), creatorID)
	if err != nil {
		if isUnique(err) {
			return protocol.Channel{}, ErrExists
		}
		return protocol.Channel{}, err
	}
	id, _ := res.LastInsertId()
	if err := addMembers(ctx, tx, id, append([]int64{creatorID}, memberIDs...)); err != nil {
		return protocol.Channel{}, err
	}
	if err := tx.Commit(); err != nil {
		return protocol.Channel{}, err
	}
	return s.Channel(ctx, id)
}

func addMembers(ctx context.Context, tx *sql.Tx, channelID int64, userIDs []int64) error {
	for _, uid := range userIDs {
		if _, err := tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO channel_members(channel_id, user_id)
			 SELECT ?, id FROM users WHERE id = ? AND status = ?`, channelID, uid, protocol.StatusActive); err != nil {
			return err
		}
	}
	return nil
}

// AddMembers thêm người vào kênh nhóm; trả về những người thực sự vừa được thêm.
func (s *Store) AddMembers(ctx context.Context, channelID int64, userIDs []int64) ([]int64, error) {
	before, err := s.ChannelMembers(ctx, channelID)
	if err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := addMembers(ctx, tx, channelID, userIDs); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	after, err := s.ChannelMembers(ctx, channelID)
	if err != nil {
		return nil, err
	}
	had := make(map[int64]bool, len(before))
	for _, id := range before {
		had[id] = true
	}
	added := []int64{}
	for _, id := range after {
		if !had[id] {
			added = append(added, id)
		}
	}
	return added, nil
}

// RemoveMember bỏ một người khỏi kênh; false nếu người đó không thuộc kênh.
func (s *Store) RemoveMember(ctx context.Context, channelID, userID int64) (bool, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM channel_members WHERE channel_id = ? AND user_id = ?`, channelID, userID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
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
		`SELECT id, sender_id, text, created_at, deleted_at IS NOT NULL FROM messages
		 WHERE channel_id = ? AND id < ? ORDER BY id DESC LIMIT ?`, channelID, before, limit)
	if err != nil {
		return nil, err
	}
	msgs := []protocol.Message{}
	for rows.Next() {
		m := protocol.Message{ChannelID: channelID, Attachments: []protocol.Attachment{}}
		var ts int64
		if err := rows.Scan(&m.ID, &m.SenderID, &m.Text, &ts, &m.Deleted); err != nil {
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

// ---------- xoá tin nhắn ----------

// MessageInfo là thông tin cần để kiểm tra quyền xoá.
type MessageInfo struct {
	ID        int64
	ChannelID int64
	SenderID  int64
	CreatedAt time.Time
	Deleted   bool
}

func (s *Store) MessageInfo(ctx context.Context, id int64) (MessageInfo, error) {
	var mi MessageInfo
	var ts int64
	err := s.db.QueryRowContext(ctx,
		`SELECT id, channel_id, sender_id, created_at, deleted_at IS NOT NULL FROM messages WHERE id = ?`, id).
		Scan(&mi.ID, &mi.ChannelID, &mi.SenderID, &ts, &mi.Deleted)
	if errors.Is(err, sql.ErrNoRows) {
		return mi, ErrNotFound
	}
	mi.CreatedAt = time.UnixMilli(ts).UTC()
	return mi, err
}

// Message trả về một tin nhắn kèm file đính kèm.
func (s *Store) Message(ctx context.Context, id int64) (protocol.Message, error) {
	mi, err := s.MessageInfo(ctx, id)
	if err != nil {
		return protocol.Message{}, err
	}
	msgs, err := s.Messages(ctx, mi.ChannelID, id+1, 1)
	if err != nil {
		return protocol.Message{}, err
	}
	if len(msgs) == 0 || msgs[0].ID != id {
		return protocol.Message{}, ErrNotFound
	}
	return msgs[0], nil
}

// DeleteMessage xoá mềm tin nhắn: xoá nội dung và mọi file đính kèm (giữ hàng để
// phân trang không lệch). Trả về đường dẫn (tương đối) các file cần xoá khỏi đĩa.
func (s *Store) DeleteMessage(ctx context.Context, id int64) ([]string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	paths, err := attachmentPaths(ctx, tx, `SELECT path FROM attachments WHERE message_id = ?`, id)
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM attachments WHERE message_id = ?`, id); err != nil {
		return nil, err
	}
	res, err := tx.ExecContext(ctx, `UPDATE messages SET text = '', deleted_at = ? WHERE id = ?`, time.Now().UnixMilli(), id)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrNotFound
	}
	return paths, tx.Commit()
}

// DeleteAttachment bỏ một file khỏi tin nhắn. Nếu tin không còn chữ và file nào
// thì tin được đánh dấu đã xoá. Trả về đường dẫn file cần xoá khỏi đĩa.
func (s *Store) DeleteAttachment(ctx context.Context, messageID, attachmentID int64) (string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var path string
	err = tx.QueryRowContext(ctx, `SELECT path FROM attachments WHERE id = ? AND message_id = ?`, attachmentID, messageID).Scan(&path)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM attachments WHERE id = ?`, attachmentID); err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE messages SET deleted_at = ? WHERE id = ? AND text = ''
		 AND NOT EXISTS (SELECT 1 FROM attachments WHERE message_id = ?)`, time.Now().UnixMilli(), messageID, messageID); err != nil {
		return "", err
	}
	return path, tx.Commit()
}

func attachmentPaths(ctx context.Context, tx *sql.Tx, q string, args ...any) ([]string, error) {
	rows, err := tx.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ---------- ảnh đại diện ----------

// SetAvatar lưu đường dẫn ảnh đại diện (tương đối trong uploads; rỗng = gỡ ảnh) và
// tăng phiên bản để client tải lại. Trả về đường dẫn cũ (để xoá file) và user mới.
func (s *Store) SetAvatar(ctx context.Context, userID int64, path string) (old string, u protocol.User, err error) {
	var oldNull sql.NullString
	if err := s.db.QueryRowContext(ctx, `SELECT avatar_path FROM users WHERE id = ?`, userID).Scan(&oldNull); errors.Is(err, sql.ErrNoRows) {
		return "", u, ErrNotFound
	} else if err != nil {
		return "", u, err
	}
	var q string
	var args []any
	if path == "" {
		q, args = `UPDATE users SET avatar_path = NULL, avatar_ver = 0 WHERE id = ?`, []any{userID}
	} else {
		// Dùng thời gian (ms) làm phiên bản để không trùng với ảnh đã cache trước đó.
		q, args = `UPDATE users SET avatar_path = ?, avatar_ver = ? WHERE id = ?`, []any{path, time.Now().UnixMilli(), userID}
	}
	if _, err := s.db.ExecContext(ctx, q, args...); err != nil {
		return "", u, err
	}
	u, err = s.User(ctx, userID)
	return oldNull.String, u, err
}

// AvatarPath trả về đường dẫn ảnh đại diện (ErrNotFound nếu chưa có).
func (s *Store) AvatarPath(ctx context.Context, userID int64) (string, error) {
	var p sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT avatar_path FROM users WHERE id = ?`, userID).Scan(&p)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !p.Valid) {
		return "", ErrNotFound
	}
	return p.String, err
}
