#!/bin/sh
# Cài hoặc cập nhật chat-server trên Linux dùng systemd.
#
#   sudo ./install.sh                                   # HTTPS (chứng chỉ tự ký), cổng 8443
#   sudo ./install.sh --port 9000
#   sudo ./install.sh --tls-cert server.crt --tls-key server.key   # chứng chỉ riêng
#   sudo ./install.sh --http                            # HTTP không mã hoá (chỉ để thử)
#   sudo ./install.sh --admin admin --admin-password 'MatKhau123'
#
# Mặc định máy chủ tự tạo chứng chỉ tự ký trong /var/lib/chat-server/tls và in
# "mã xác nhận": ứng dụng hiện mã này lần đầu kết nối để nhân viên so khớp.
# Chạy lại script để cập nhật phiên bản mới: file chạy được thay, dữ liệu và
# file cấu hình /etc/chat-server/chat-server.env được giữ nguyên
# (trừ khi truyền --port/--tls-*/--http thì cấu hình được ghi lại).
set -eu

HERE=$(cd "$(dirname "$0")" && pwd)
BIN_SRC="$HERE/chat-server"
INSTALL_DIR=/opt/chat-server
DATA_DIR=/var/lib/chat-server
CONF_DIR=/etc/chat-server
UNIT=/etc/systemd/system/chat-server.service
SVC_USER=chat

PORT=""
TLS_CERT=""
TLS_KEY=""
PLAIN_HTTP=0
ADMIN=""
ADMIN_PASS=""
ADMIN_NAME="Quản trị"

die() { echo "Lỗi: $*" >&2; exit 1; }

while [ $# -gt 0 ]; do
	case "$1" in
	--port) PORT="$2"; shift 2 ;;
	--tls-cert) TLS_CERT="$2"; shift 2 ;;
	--tls-key) TLS_KEY="$2"; shift 2 ;;
	--http) PLAIN_HTTP=1; shift ;;
	--admin) ADMIN="$2"; shift 2 ;;
	--admin-password) ADMIN_PASS="$2"; shift 2 ;;
	--admin-name) ADMIN_NAME="$2"; shift 2 ;;
	--bin) BIN_SRC="$2"; shift 2 ;;
	-h|--help) sed -n '2,16p' "$0"; exit 0 ;;
	*) die "tham số không hợp lệ: $1 (xem --help)" ;;
	esac
done

[ "$(id -u)" -eq 0 ] || die "cần chạy bằng root (sudo)"
command -v systemctl >/dev/null || die "máy này không dùng systemd"
[ -f "$BIN_SRC" ] || die "không thấy file chạy $BIN_SRC (dùng --bin để chỉ đường dẫn)"
[ -f "$HERE/chat-server.service" ] || die "thiếu chat-server.service cạnh script"
if [ -n "$TLS_CERT" ] || [ -n "$TLS_KEY" ]; then
	[ -f "$TLS_CERT" ] && [ -f "$TLS_KEY" ] || die "--tls-cert và --tls-key phải cùng có và trỏ tới file tồn tại"
	[ "$PLAIN_HTTP" -eq 0 ] || die "--http không dùng cùng --tls-cert/--tls-key"
fi
if [ -n "$ADMIN" ] && [ ${#ADMIN_PASS} -lt 8 ]; then
	die "--admin-password phải có ít nhất 8 ký tự"
fi

# 1. Tài khoản hệ thống chạy dịch vụ (không đăng nhập được)
if ! id "$SVC_USER" >/dev/null 2>&1; then
	echo "Tạo user hệ thống '$SVC_USER'"
	useradd --system --home-dir "$DATA_DIR" --shell /usr/sbin/nologin "$SVC_USER"
fi

# 2. Thư mục
install -d -m 0755 "$INSTALL_DIR"
install -d -m 0750 -o "$SVC_USER" -g "$SVC_USER" "$DATA_DIR"
install -d -m 0750 -o root -g "$SVC_USER" "$CONF_DIR"

# 3. File chạy (dừng dịch vụ trước nếu đang chạy để thay file)
WAS_RUNNING=0
if systemctl is-active --quiet chat-server; then
	WAS_RUNNING=1
	systemctl stop chat-server
fi
install -m 0755 "$BIN_SRC" "$INSTALL_DIR/chat-server"

# 4. Chứng chỉ TLS
if [ -n "$TLS_CERT" ]; then
	install -m 0644 -o root -g "$SVC_USER" "$TLS_CERT" "$CONF_DIR/server.crt"
	install -m 0640 -o root -g "$SVC_USER" "$TLS_KEY" "$CONF_DIR/server.key"
fi

# 5. File cấu hình: giữ bản cũ, chỉ ghi lại khi lần đầu cài hoặc có tham số mới
ENV_FILE="$CONF_DIR/chat-server.env"
if [ ! -f "$ENV_FILE" ] || [ -n "$PORT" ] || [ -n "$TLS_CERT" ] || [ "$PLAIN_HTTP" -eq 1 ]; then
	if [ -z "$PORT" ] && [ -f "$ENV_FILE" ]; then
		PORT=$(sed -n 's/^CHAT_OPTS=.*-addr [^:]*:\([0-9]*\).*/\1/p' "$ENV_FILE")
	fi
	PORT=${PORT:-8443}
	OPTS="-addr :$PORT"
	if [ "$PLAIN_HTTP" -eq 1 ]; then
		OPTS="$OPTS -http"
	elif [ -n "$TLS_CERT" ] || { [ -f "$ENV_FILE" ] && grep -q '^CHAT_OPTS=.*-tls-cert' "$ENV_FILE"; }; then
		OPTS="$OPTS -tls-cert $CONF_DIR/server.crt -tls-key $CONF_DIR/server.key"
	elif [ -f "$ENV_FILE" ] && grep -q '^CHAT_OPTS=.*-http' "$ENV_FILE"; then
		OPTS="$OPTS -http" # giữ lựa chọn HTTP cũ khi chỉ đổi cổng
	fi
	if [ -f "$HERE/chat-server.env" ]; then
		grep -v '^CHAT_OPTS=' "$HERE/chat-server.env" > "$ENV_FILE.tmp"
	else
		: > "$ENV_FILE.tmp"
	fi
	echo "CHAT_OPTS=$OPTS" >> "$ENV_FILE.tmp"
	install -m 0640 -o root -g "$SVC_USER" "$ENV_FILE.tmp" "$ENV_FILE"
	rm -f "$ENV_FILE.tmp"
fi

# 6. Unit systemd
install -m 0644 "$HERE/chat-server.service" "$UNIT"
systemctl daemon-reload
systemctl enable chat-server >/dev/null

# 7. Tài khoản quản trị đầu tiên (chạy bằng user dịch vụ để chat.db đúng quyền)
if [ -n "$ADMIN" ]; then
	runuser -u "$SVC_USER" -- "$INSTALL_DIR/chat-server" useradd -data "$DATA_DIR" \
		-u "$ADMIN" -p "$ADMIN_PASS" -name "$ADMIN_NAME" || echo "Cảnh báo: không tạo được tài khoản $ADMIN (có thể đã tồn tại)"
fi

# 8. Chứng chỉ tự ký (khi không dùng chứng chỉ riêng và không chạy HTTP): tạo
#    trước bằng user dịch vụ để in mã xác nhận; máy chủ cũng tự tạo nếu thiếu.
MODE=selfsigned
grep -q '^CHAT_OPTS=.*-tls-cert' "$ENV_FILE" && MODE=custom
grep -q '^CHAT_OPTS=.*-http' "$ENV_FILE" && MODE=http
FINGERPRINT=""
case "$MODE" in
selfsigned) FINGERPRINT=$(runuser -u "$SVC_USER" -- "$INSTALL_DIR/chat-server" cert -data "$DATA_DIR") || FINGERPRINT="" ;;
custom) FINGERPRINT=$("$INSTALL_DIR/chat-server" cert -tls-cert "$CONF_DIR/server.crt") || FINGERPRINT="" ;;
esac

systemctl start chat-server
sleep 1
if ! systemctl is-active --quiet chat-server; then
	journalctl -u chat-server -n 20 --no-pager >&2 || true
	die "dịch vụ không khởi động được (xem log ở trên)"
fi

[ "$WAS_RUNNING" -eq 1 ] && ACTION="Đã cập nhật" || ACTION="Đã cài"
SCHEME=https
[ "$MODE" = http ] && SCHEME=http
PORT_NOW=$(sed -n 's/^CHAT_OPTS=.*-addr [^:]*:\([0-9]*\).*/\1/p' "$ENV_FILE")
IP=$(hostname -I 2>/dev/null | awk '{print $1}')

cat <<EOF

$ACTION chat-server.
  Địa chỉ cho client : $SCHEME://${IP:-<ip-máy-chủ>}:${PORT_NOW:-8443}
  Dữ liệu            : $DATA_DIR (sao lưu thư mục này)
  Cấu hình           : $ENV_FILE
  Xem log            : journalctl -u chat-server -f
EOF
if [ "$MODE" = http ]; then
	echo "  CẢNH BÁO           : máy chủ chạy HTTP KHÔNG mã hoá (bỏ --http rồi cài lại để bật HTTPS)"
elif [ -n "$FINGERPRINT" ]; then
	cat <<EOF
  Mã xác nhận        : $FINGERPRINT
                       (ứng dụng hiện mã này khi kết nối lần đầu: nhân viên so khớp rồi bấm "Tin cậy";
                        in lại: sudo runuser -u $SVC_USER -- $INSTALL_DIR/chat-server cert -data $DATA_DIR)
EOF
fi
cat <<EOF

Tạo tài khoản nhân viên:
  sudo runuser -u $SVC_USER -- $INSTALL_DIR/chat-server useradd -data $DATA_DIR -u lan -p 'MatKhau456' -name "Nguyễn Thị Lan"

Nhớ mở cổng ${PORT_NOW:-8443}/tcp trên tường lửa nếu có (ufw allow ${PORT_NOW:-8443}/tcp).
EOF
