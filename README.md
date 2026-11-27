# Chat nội bộ

Ứng dụng chat cho mạng nội bộ công ty (không cần internet). Gồm hai phần:

- **chat-server**: viết bằng Go, build ra 1 file chạy duy nhất, dữ liệu lưu trong SQLite và thư mục `uploads/`.
- **client desktop**: viết bằng Wails v2 (lõi Go, giao diện React + TypeScript). Bản macOS khoảng 10 MB, bản Windows khoảng 12 MB, dùng WebView có sẵn của hệ điều hành.

Tính năng: đăng nhập, kênh nhóm (`#general` và các kênh tự tạo), nhắn riêng 1-1, trạng thái online, gửi và nhận file đính kèm (ảnh có xem trước; zip, Word, Excel, PowerPoint, PDF…, tối đa 100 MB mỗi file), kéo-thả file vào cửa sổ, thông báo hệ thống và số tin chưa đọc, tự kết nối lại khi rớt mạng.

## Cấu trúc

```
shared/protocol/     kiểu dữ liệu và sự kiện dùng chung cho server và client
server/              chat-server
  internal/store     SQLite (modernc.org/sqlite, không CGO) và migration
  internal/auth      bcrypt, token phiên (DB chỉ lưu SHA-256 của token)
  internal/hub       quản lý kết nối WebSocket, phát sự kiện, trạng thái online
  internal/api       REST, upload/download, WebSocket
client/              ứng dụng Wails
  app.go             các method Go mà frontend gọi được, chuyển sự kiện sang frontend
  internal/net       HTTP và WebSocket client (tự kết nối lại)
  internal/config    cấu hình: địa chỉ server, token
  frontend/src       React + TypeScript
```

Mọi kết nối mạng của client đều chạy ở phía Go. WebView chỉ gọi các method đã bind. Nhờ vậy không bị vướng CORS hay chứng chỉ tự ký, và token không lộ ra JavaScript. Ảnh xem trước được tải qua `/attach/{id}`: client Go nhận yêu cầu này rồi gọi tiếp lên server kèm token.

## Cài công cụ

Cần Go 1.26 trở lên, Node.js 20 trở lên và Wails CLI:

```sh
go install github.com/wailsapp/wails/v2/cmd/wails@latest
wails doctor
```

Trên Windows cần WebView2 Runtime. Windows 10/11 thường đã có sẵn.

## Chạy thử

```sh
# 1. Tạo tài khoản rồi chạy server
cd server
go run . useradd -u admin -p 'MatKhau123' -name "Quản trị"
go run . useradd -u lan   -p 'MatKhau456' -name "Nguyễn Thị Lan"
go run . -addr :8443 -data ./data

# 2. Chạy client ở chế độ dev (tự tải lại khi sửa code)
cd client && wails dev
```

Muốn chạy 2 tài khoản trên cùng một máy để thử chat qua lại, dùng biến môi trường `CHATAPP_PROFILE`. Mỗi profile có cấu hình riêng:

```sh
CHATAPP_PROFILE=a "client/build/bin/Chat nội bộ.app/Contents/MacOS/ChatNoiBo" &
CHATAPP_PROFILE=b "client/build/bin/Chat nội bộ.app/Contents/MacOS/ChatNoiBo" &
```

## Build và phân phối

```sh
make server-linux server-windows   # dist/chat-server-*
make client                        # client/build/bin/Chat nội bộ.app (macOS)
make client-windows                # client/build/bin/ChatNoiBo.exe (cross-compile từ macOS/Linux)
make client-windows-installer      # bộ cài NSIS (cần makensis)
make test
```

Các lệnh của server:

| Lệnh | Ý nghĩa |
|---|---|
| `chat-server [-addr :8443] [-data ./data] [-max-upload-mb 100] [-tls-cert f -tls-key f]` | chạy server |
| `chat-server useradd -u <user> -p <mật khẩu> [-name "Tên"]` | tạo tài khoản (mật khẩu ít nhất 8 ký tự) |
| `chat-server passwd -u <user> -p <mật khẩu mới>` | đổi mật khẩu và hủy các phiên đăng nhập cũ |

**Sao lưu:** chép cả thư mục `data/` (gồm `chat.db`, `chat.db-wal` và `uploads/`). Nên dừng server trước khi chép, hoặc dùng `sqlite3 chat.db ".backup backup.db"`.

## Triển khai trong mạng nội bộ

- **Cùng LAN:** client nhập địa chỉ kiểu `http://192.168.1.10:8443`. Nên tạo bản ghi DNS nội bộ như `chat.congty.local` để không phải nhớ IP.
- **Qua máy NAT** (chi nhánh hoặc mạng con khác): forward cổng TCP 8443 trên máy NAT về máy chủ chat. An toàn hơn là nối các mạng bằng VPN site-to-site như WireGuard rồi dùng IP nội bộ.
- **HTTPS (nên bật):** cấp chứng chỉ từ CA nội bộ rồi chạy `-tls-cert server.crt -tls-key server.key`. Client sẽ tin chứng chỉ nếu CA đã được cài vào máy (qua GPO hoặc Keychain). Nếu chưa cài, điền đường dẫn file CA vào `caFile` trong file cấu hình client:
  - macOS: `~/Library/Application Support/chatapp/config.json`
  - Windows: `%APPDATA%\chatapp\config.json`
- **Chạy như dịch vụ:** Linux dùng systemd (`ExecStart=/opt/chat/chat-server -data /var/lib/chat`). Windows dùng NSSM hoặc `sc create`.

## Giao thức

REST (header `Authorization: Bearer <token>`):

| Method | Đường dẫn | |
|---|---|---|
| POST | `/api/login` | `{username,password}` → `{token,user}` |
| POST | `/api/logout` | |
| GET | `/api/me`, `/api/users`, `/api/channels` | |
| POST | `/api/channels` | `{name}` tạo kênh nhóm |
| POST | `/api/dm/{userId}` | lấy hoặc tạo kênh nhắn riêng |
| GET | `/api/channels/{id}/messages?before=&limit=` | lịch sử, phân trang lùi |
| POST | `/api/files` | multipart, field `file` → `Attachment` |
| GET | `/api/files/{id}[?inline=1]` | tải file (kiểm tra quyền thành viên kênh) |
| GET | `/ws` | WebSocket |

WebSocket dùng gói `{type, data}`. Client gửi `message.send`. Server gửi `message.new`, `presence`, `channel.new` và `error`. Muốn gửi file kèm tin nhắn thì upload trước, sau đó gửi `message.send` kèm `attachmentIds`.

## Bước tiếp theo (chưa có trong bản khung)

- Sửa/xóa tin nhắn, reaction, trả lời theo luồng
- Tìm kiếm tin nhắn (SQLite FTS5)
- Trạng thái đã đọc đồng bộ giữa các máy (hiện số chưa đọc chỉ lưu ở client)
- Đăng nhập bằng Active Directory/LDAP
- Lưu token trong Keychain/Credential Manager thay vì file cấu hình
- Client tự cập nhật từ server nội bộ
- Kênh riêng tư và phân quyền quản trị kênh
- Bảo mật bản dev: ký mã (code signing) bản macOS/Windows để thông báo hệ thống hoạt động ổn định
