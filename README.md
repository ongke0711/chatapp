# Gửi tin nhắn nội bộ (Chat nội bộ)

Ứng dụng chat cho mạng nội bộ công ty (không cần internet). Gồm hai phần:

- **chat-server**: viết bằng Go, build ra 1 file chạy duy nhất, dữ liệu lưu trong SQLite và thư mục `uploads/`.
- **client desktop**: viết bằng Wails v2 (lõi Go, giao diện React + TypeScript). Bản macOS khoảng 10 MB, bản Windows khoảng 12 MB, dùng WebView có sẵn của hệ điều hành.

Tính năng:

- **Chat:** nhóm chat có thành viên riêng (người tạo nhóm và quản trị thêm/bớt người, thành viên tự rời được; kênh mặc định — ban đầu tên `general` — gồm mọi người), nhắn riêng 1-1, trạng thái online, số tin chưa đọc, thông báo hệ thống, tự kết nối lại khi rớt mạng (ping hai chiều, chịu được máy ảo/máy ngủ trả lời chậm).
- **Nhóm:** tên có dấu và khoảng trắng; quản trị đổi tên mọi nhóm (kể cả kênh mặc định), người tạo đổi tên nhóm của mình.
- **Xoá tin:** người gửi xoá tin nhắn hoặc từng file đính kèm của mình trong vòng 60 phút; quản trị xoá được mọi lúc. Tin đã xoá hiện "Tin nhắn đã bị xoá", file bị xoá khỏi đĩa máy chủ.
- **File:** ảnh (có xem trước), txt, log, md, json, csv, Word, Excel, PowerPoint, OpenDocument, PDF, zip/7z/rar; tối đa 100 MB mỗi file; kéo-thả vào cửa sổ.
- **Tài khoản:** ảnh đại diện (PNG/JPEG/GIF/WebP, máy chủ cắt vuông và thu về 256×256), tự đăng ký (chờ quản trị duyệt), quên mật khẩu (gửi yêu cầu, quản trị đặt mật khẩu tạm, người dùng phải đổi khi đăng nhập), đổi mật khẩu.
- **Quản trị:** duyệt/từ chối đăng ký, tạo tài khoản, đặt lại mật khẩu, vô hiệu hoá tài khoản (tin nhắn cũ được giữ), **sao lưu / phục hồi** toàn bộ dữ liệu ngay trong ứng dụng.
- **Giao diện:** 4 bộ màu cho menu (Navy đêm & vàng — mặc định, Lục bảo & champagne, Than chì & xanh hoàng gia, Đỏ rượu vang & vàng hồng), chọn ở Tài khoản → Giao diện; khung chat trắng; địa chỉ máy chủ ẩn sau nút Cài đặt ở màn hình đăng nhập và được nhớ cho lần sau.

## Cấu trúc

```
shared/protocol/     kiểu dữ liệu và sự kiện dùng chung cho server và client
server/              chat-server
  internal/store     SQLite (modernc.org/sqlite, không CGO) và migration
  internal/auth      bcrypt, token phiên (DB chỉ lưu SHA-256 của token)
  internal/hub       quản lý kết nối WebSocket, phát sự kiện, trạng thái online, ping giữ kết nối
  internal/api       REST, upload/download, WebSocket, ảnh đại diện, xoá tin, sao lưu/phục hồi
  internal/backup    tạo/kiểm tra/phục hồi file sao lưu (.zip)
client/              ứng dụng Wails
  app.go             các method Go mà frontend gọi được, chuyển sự kiện sang frontend
  internal/net       HTTP và WebSocket client (tự kết nối lại)
  internal/config    cấu hình: địa chỉ server, token
  frontend/src       React + TypeScript
```

Mọi kết nối mạng của client đều chạy ở phía Go. WebView chỉ gọi các method đã bind. Nhờ vậy không bị vướng CORS, client tự kiểm tra chứng chỉ tự ký theo mã đã ghim, và token không lộ ra JavaScript. Ảnh xem trước được tải qua `/attach/{id}`: client Go nhận yêu cầu này rồi gọi tiếp lên server kèm token.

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
go run . useradd -u admin -p 'MatKhau123' -name "Quản trị" -admin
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
make server-bundle                 # dist/chat-server-linux-amd64.tar.gz (file chạy + script cài systemd)
make client                        # client/build/bin/Chat nội bộ.app (macOS, kiến trúc của máy build)
make client-mac-universal          # dist/ChatNoiBo-macos-universal.zip (Intel + Apple Silicon)
make client-windows                # client/build/bin/ChatNoiBo.exe (cross-compile từ macOS/Linux)
make client-windows-installer      # bộ cài NSIS (cần makensis)
make client-windows-package        # dist/ChatNoiBo-windows-{amd64,arm64}.zip (không cần makensis)
make server-windows-arm64          # dist/chat-server-windows-arm64.exe (Windows 11 ARM)
make server-windows-package        # dist/chat-server-windows-amd64.zip (bộ cài .bat, xem bên dưới)
make server-windows-arm64-package  # dist/chat-server-windows-arm64.zip
make client-windows-arm64          # client/build/bin/ChatNoiBo-arm64.exe (Windows 11 ARM)
make client-windows-arm64-installer # bộ cài NSIS cho Windows 11 ARM (cần makensis)
make release                       # mọi gói phát hành: 2 zip server Windows, tar.gz Linux, zip client macOS, 2 zip client Windows
make test
```

**Bộ cài Windows (makensis) trên Mac không có Homebrew:** có Homebrew thì chỉ cần `brew install makensis`. Không có thì build makensis từ mã nguồn NSIS 3.11 vào `~/.local/nsis` (Makefile tự thêm `~/.local/bin` vào PATH):

1. Tải `nsis-3.11-src.tar.bz2` và `nsis-3.11.zip` (bản Windows, chứa Stubs/Plugins/Include) từ sourceforge.net/projects/nsis, giải nén.
2. `pip3 install --user scons`
3. Vá `WCToUTF16LEHlpr::Create` trong `Source/utf.cpp` để tự chuyển wchar_t → UTF-16LE thay vì gọi iconv: iconv của macOS từ chối các mã ký tự nội bộ NSIS dùng cho hằng số shell, makensis bị dừng với lỗi `std::bad_alloc`.
4. Trong thư mục mã nguồn: `scons SKIPSTUBS=all SKIPPLUGINS=all SKIPUTILS=all SKIPMISC=all NSIS_CONFIG_CONST_DATA_PATH=no makensis`
5. Chép thư mục `nsis-3.11` (bản Windows) thành `~/.local/nsis`, chép `build/urelease/makensis/makensis` vào `~/.local/nsis/bin/`.
6. Tạo `~/.local/bin/makensis` là script gọi `$HOME/.local/nsis/bin/makensis -INPUTCHARSET UTF8 "$@"` (không dùng symlink: makensis tìm Stubs theo đường dẫn của chính nó; `-INPUTCHARSET UTF8` để đọc đúng tên tiếng Việt).

Bộ cài nằm ở `dist/ChatNoiBo-windows-{amd64,arm64}-installer.exe`, cài vào Program Files và tạo lối tắt Start Menu/Desktop.

**Mở app macOS chưa ký số:** macOS chặn app tải về chưa được Apple notarize ("Not Opened"). Mỗi máy làm một lần: System Settings → Privacy & Security → **Open Anyway**, hoặc `xattr -dr com.apple.quarantine "/Applications/Chat nội bộ.app"`. Muốn bỏ hẳn bước này cần tài khoản Apple Developer (99 USD/năm) để ký Developer ID và notarize.

**Điền sẵn địa chỉ máy chủ:** truyền `SERVER_URL` khi build client để màn hình đăng nhập có sẵn địa chỉ, nhân viên chỉ cần nhập tài khoản. Người dùng vẫn sửa được ô này, và sau lần đăng nhập đầu, địa chỉ lưu trong `config.json` được ưu tiên.

```sh
make client-mac-universal client-windows-installer SERVER_URL=https://chat.congty.local:8443
```

**Cài server trên Windows (trình quản lý có giao diện):** chép `dist/chat-server-windows-amd64.zip` (hoặc bản `arm64`) sang máy chủ, giải nén, nhấp đúp `QuanLyMayChu.exe` (tự xin quyền Administrator) → Cài đặt / Cập nhật. Trình quản lý cài vào `C:\ChatServer`, tạo tài khoản quản trị (và nhân viên từ `nhan-vien.csv` nếu có), mở tường lửa, tạo tác vụ tự chạy khi bật máy, tạo lối tắt "Máy chủ Chat" trên Desktop/Start Menu; sau đó dùng để bật/tắt, bật/tắt tự chạy, sao lưu, xem nhật ký và gỡ cài đặt. Mã nguồn ở [manager/](manager/) (Wails, giao diện HTML/JS thuần trong `manager/frontend/dist`, thao tác trong `manager/internal/ops`). Bộ cài .bat cũ vẫn có trong gói, ở thư mục `du-phong-bat\` (dùng khi máy chủ không mở được trình quản lý, vd. thiếu WebView2). Trình quản lý và bộ cài .bat dùng chung thư mục, tác vụ và quy tắc tường lửa nên dùng xen kẽ được.

**Cài server trên Windows (bộ cài .bat):** chép `dist/chat-server-windows-amd64.zip` (hoặc bản `arm64`) sang máy chủ, giải nén, sửa `nhan-vien.csv` nếu muốn tạo sẵn tài khoản nhân viên, rồi nhấp đúp `cai-dat.bat`. Script hỏi cổng và tài khoản quản trị, chép chương trình vào `C:\ChatServer`, mở tường lửa, cho server tự chạy khi bật máy (Task Scheduler, không cần đăng nhập Windows), tuỳ chọn tắt chế độ ngủ, tạo lối tắt trên Desktop và in địa chỉ để nhập vào client. Chạy lại để cập nhật (giữ dữ liệu); `go-cai-dat.bat` để gỡ. Nguồn của bộ cài nằm ở [deploy/windows/](deploy/windows/).

**Bật/tắt máy chủ Windows:** lối tắt trên Desktop (bản gốc ở `C:\ChatServer`):

| Lối tắt / file | Việc làm |
|---|---|
| Máy chủ Chat - Quản lý (`quan-ly-may-chu.bat`) | xem trạng thái và địa chỉ; bật, tắt, khởi động lại; bật/tắt tự chạy khi bật máy; sao lưu vào `C:\ChatServer\sao-luu`; xem log |
| Máy chủ Chat - Bật (`bat-may-chu.bat`) | bật máy chủ |
| Máy chủ Chat - Tắt (`tat-may-chu.bat`) | tắt máy chủ |
| `khoi-dong-lai-may-chu.bat` | khởi động lại |

Máy chủ chạy trong máy ảo trên Mac (VMware Fusion/Parallels): dùng mạng **Bridged**, tắt tạm dừng máy ảo khi không dùng và không cho Mac tự ngủ; xem `HUONG-DAN.txt` trong gói cài.

**Cài server trên Linux (systemd):** chép `dist/chat-server-linux-amd64.tar.gz` lên máy chủ rồi chạy:

```sh
tar xzf chat-server-linux-amd64.tar.gz && cd chat-server
sudo ./install.sh --admin admin --admin-password 'MatKhau123'
# Mặc định HTTPS với chứng chỉ tự ký; script in địa chỉ https://… và "mã xác nhận".
# Chứng chỉ riêng: --tls-cert server.crt --tls-key server.key ; HTTP thường (chỉ để thử): --http ; đổi cổng: --port 9000
```

Script tạo user hệ thống `chat`, cài file chạy vào `/opt/chat-server`, dữ liệu vào `/var/lib/chat-server`, cấu hình vào `/etc/chat-server/chat-server.env`, rồi bật dịch vụ `chat-server`. Muốn cập nhật phiên bản thì chạy lại `sudo ./install.sh` với gói mới: dữ liệu và cấu hình được giữ nguyên. Thêm tài khoản:

```sh
sudo runuser -u chat -- /opt/chat-server/chat-server useradd -data /var/lib/chat-server -u lan -p 'MatKhau456' -name "Nguyễn Thị Lan"
```

Các lệnh của server:

| Lệnh | Ý nghĩa |
|---|---|
| `chat-server [-addr :8443] [-data ./data] [-max-upload-mb 100] [-tls-cert f -tls-key f \| -http]` | chạy server; mặc định HTTPS với chứng chỉ tự ký tự tạo trong `data/tls/`, `-http` để chạy HTTP không mã hoá |
| `chat-server cert [-renew]` | in mã xác nhận chứng chỉ tự ký (tạo nếu chưa có); `-renew` tạo khoá mới, mọi client phải xác nhận lại |
| `chat-server useradd -u <user> -p <mật khẩu> [-name "Tên"] [-admin]` | tạo tài khoản (mật khẩu ít nhất 8 ký tự); `-admin` cấp quyền quản trị |
| `chat-server passwd -u <user> -p <mật khẩu mới>` | đổi mật khẩu và hủy các phiên đăng nhập cũ |
| `chat-server setadmin -u <user> [-off]` | cấp (hoặc bỏ) quyền quản trị; dùng khi nâng cấp từ bản cũ chưa có quản trị |
| `chat-server import -csv nhan-vien.csv` | tạo hàng loạt tài khoản; mỗi dòng `username,tên hiển thị,mật khẩu`, dòng tiêu đề bắt đầu bằng `username` được bỏ qua; tài khoản tạo ra phải đổi mật khẩu ở lần đăng nhập đầu |
| `chat-server backup [-out file.zip]` | sao lưu (chạy được khi server đang chạy) |
| `chat-server restore -in file.zip` | phục hồi khi server **đã tắt**; dữ liệu cũ chuyển vào `data/before-restore-<thời gian>/` |

Mọi lệnh đều nhận `-data <thư mục>` (mặc định `./data`).

**Sao lưu / phục hồi:** quản trị mở Quản trị → Sao lưu trong ứng dụng: "Sao lưu ngay" tải về một file `.zip` (`manifest.json`, bản chụp `chat.db`, thư mục `uploads/`); "Phục hồi" gửi file đó lên, máy chủ kiểm tra (zip hợp lệ, `integrity_check`, phiên bản schema không mới hơn máy chủ), thay dữ liệu, giữ bản cũ trong `data/before-restore-<thời gian>/` và ngắt mọi kết nối để client tải lại. Ngoài ứng dụng thì dùng lệnh `backup`/`restore` ở trên.

## Triển khai trong mạng nội bộ

- **Cùng LAN:** client nhập địa chỉ kiểu `https://192.168.1.10:8443` (gõ thiếu `https://` thì client tự thêm). Nên tạo bản ghi DNS nội bộ như `chat.congty.local` để không phải nhớ IP.
- **Qua máy NAT** (chi nhánh hoặc mạng con khác): forward cổng TCP 8443 trên máy NAT về máy chủ chat. An toàn hơn là nối các mạng bằng VPN site-to-site như WireGuard rồi dùng IP nội bộ.
- **HTTPS (mặc định):** lần đầu chạy, chat-server tự tạo chứng chỉ tự ký (ECDSA P-256, hạn 20 năm, ghi tên máy và các IP) trong `data/tls/` và in **mã xác nhận** (SHA-256 khoá công khai, dạng `DFEA 19BB …`). Các bộ cài và trình quản lý in mã này cạnh địa chỉ, `chat-server cert` in lại. Lần đầu nhân viên lưu địa chỉ máy chủ, ứng dụng hiện mã: so khớp rồi bấm *Tin cậy*, client ghi nhớ mã (mục `pins` trong `config.json`) và từ chối kết nối nếu mã đổi (cảnh báo đỏ, hỏi lại). Thư mục `data/tls/` không nằm trong file sao lưu và được giữ khi phục hồi; cài lại máy chủ mới hoàn toàn thì nhân viên phải xác nhận mã mới.
- **Nâng cấp từ bản HTTP:** cập nhật máy chủ là chuyển sang HTTPS (trừ khi chạy `-http`). Client đã lưu `http://…` tự chuyển sang `https://…` và hỏi xác nhận mã ở lần đăng nhập kế tiếp. Client bản cũ không kết nối được tới máy chủ HTTPS tự ký, nên cập nhật ứng dụng cho nhân viên cùng lúc.
- **Chứng chỉ riêng từ CA nội bộ:** chạy `-tls-cert server.crt -tls-key server.key`. Client tin chứng chỉ (không hỏi mã) nếu CA đã được cài vào máy (qua GPO hoặc Keychain). Nếu chưa cài, điền đường dẫn file CA vào `caFile` trong file cấu hình client:
  - macOS: `~/Library/Application Support/chatapp/config.json`
  - Windows: `%APPDATA%\chatapp\config.json`
- **Chạy như dịch vụ:** Linux dùng `deploy/install.sh` (xem mục trên, unit mẫu ở `deploy/chat-server.service`; bật/tắt bằng `sudo systemctl start|stop|restart chat-server`, tự chạy bằng `systemctl enable`). Windows dùng bộ cài `.bat` (Task Scheduler).
- **Rớt kết nối:** server ping mỗi 25 s và chỉ ngắt khi 2 lần liền không có pong (chờ tối đa 30 s mỗi lần); client cũng ping mỗi 20 s và kết nối lại ngay. Log server ghi `ws đóng ... lý do=...` cho mỗi lần ngắt. Bản macOS tắt App Nap (`NSAppSleepDisabled`).

## Giao thức

REST (header `Authorization: Bearer <token>`):

| Method | Đường dẫn | |
|---|---|---|
| POST | `/api/login` | `{username,password}` → `{token,user}`; 403 nếu tài khoản chờ duyệt hoặc bị vô hiệu hoá |
| POST | `/api/register` | `{username,displayName,password}` tạo tài khoản chờ duyệt (công khai) |
| POST | `/api/password-reset` | `{username}` ghi nhận yêu cầu quên mật khẩu, luôn 204 (công khai) |
| POST | `/api/logout` | |
| GET | `/api/me`, `/api/users`, `/api/channels` | |
| POST | `/api/me/password` | `{oldPassword,newPassword}` |
| POST | `/api/channels` | `{name,memberIds}` tạo nhóm gồm người tạo và người được chọn |
| PATCH | `/api/channels/{id}` | `{name}` đổi tên nhóm (quản trị: mọi nhóm; người tạo: nhóm của mình) |
| DELETE | `/api/messages/{id}` | xoá tin (người gửi trong 60 phút, quản trị mọi lúc) |
| DELETE | `/api/messages/{id}/attachments/{attId}` | bỏ một file khỏi tin (cùng quyền như trên) |
| POST/DELETE | `/api/me/avatar` | đặt (multipart, field `file`, ≤ 5 MB) / gỡ ảnh đại diện |
| GET | `/api/avatars/{userId}` | ảnh đại diện PNG 256×256 |
| GET/POST | `/api/channels/{id}/members` | danh sách / thêm thành viên `{userIds}` (người tạo hoặc quản trị) |
| DELETE | `/api/channels/{id}/members/{userId}` | bớt người, hoặc tự rời nhóm |
| POST | `/api/dm/{userId}` | lấy hoặc tạo kênh nhắn riêng |
| GET | `/api/channels/{id}/messages?before=&limit=` | lịch sử, phân trang lùi |
| POST | `/api/files` | multipart, field `file` → `Attachment` |
| GET | `/api/files/{id}[?inline=1]` | tải file (kiểm tra quyền thành viên kênh) |
| GET | `/ws` | WebSocket |
| GET | `/api/admin/users`, `/api/admin/pending` | quản trị: mọi tài khoản / số việc chờ |
| POST | `/api/admin/users` | quản trị tạo tài khoản `{username,displayName,password,isAdmin}` |
| POST | `/api/admin/users/{id}/approve` | duyệt tài khoản chờ |
| POST | `/api/admin/users/{id}/password` | `{password}` đặt mật khẩu tạm (người dùng phải đổi) |
| DELETE | `/api/admin/users/{id}` | từ chối tài khoản chờ, hoặc vô hiệu hoá tài khoản đang dùng |
| GET | `/api/admin/backup` | tải file sao lưu `.zip` |
| POST | `/api/admin/restore` | multipart, field `file`: phục hồi từ file sao lưu |

Khi đang dùng mật khẩu tạm, mọi API chat và `/ws` trả 403 cho tới khi đổi mật khẩu. `/api/login`, `/api/register`, `/api/password-reset` giới hạn 20 lần/phút mỗi IP.

WebSocket dùng gói `{type, data}`. Client gửi `message.send`. Server gửi `message.new`, `presence`, `channel.new`, `channel.removed` (bị bớt khỏi nhóm), `channel.members` (số thành viên đổi), `channel.updated` (đổi tên nhóm), `message.updated` (tin bị xoá hoặc bỏ bớt file), `user.updated` (đổi ảnh đại diện), `admin.pending` (chỉ quản trị: có đăng ký hoặc yêu cầu đặt lại mật khẩu mới) và `error`. Muốn gửi file kèm tin nhắn thì upload trước, sau đó gửi `message.send` kèm `attachmentIds`.

## Bước tiếp theo (chưa có trong bản khung)

- Sửa tin nhắn, reaction, trả lời theo luồng
- Tìm kiếm tin nhắn (SQLite FTS5)
- Trạng thái đã đọc đồng bộ giữa các máy (hiện số chưa đọc chỉ lưu ở client)
- Đăng nhập bằng Active Directory/LDAP
- Tài khoản tạo từ `import -csv` chưa bị bắt đổi mật khẩu ở lần đăng nhập đầu
- Lưu token trong Keychain/Credential Manager thay vì file cấu hình
- Client tự cập nhật từ server nội bộ
- Bảo mật bản dev: ký mã (code signing) bản macOS/Windows để thông báo hệ thống hoạt động ổn định
