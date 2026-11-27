# Yêu cầu: Go 1.26+, Node.js 20+, Wails CLI v2 (go install github.com/wailsapp/wails/v2/cmd/wails@latest)
DIST := dist

# Địa chỉ máy chủ điền sẵn ở màn hình đăng nhập, ví dụ:
#   make client-mac-universal client-windows-installer SERVER_URL=https://chat.congty.local:8443
SERVER_URL ?=
CLIENT_LDFLAGS := -ldflags "-X main.defaultServerURL=$(SERVER_URL)"

.PHONY: all server server-linux server-linux-arm64 server-windows server-windows-arm64 server-bundle \
	client client-mac-universal client-windows client-windows-installer \
	client-windows-arm64 client-windows-arm64-installer dev run-server test clean

all: server-linux server-windows client client-windows

# ---------- server (1 file chạy, không cần CGO) ----------
server:
	cd server && go build -trimpath -ldflags "-s -w" -o ../$(DIST)/chat-server .

server-linux:
	cd server && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o ../$(DIST)/chat-server-linux-amd64 .

server-linux-arm64:
	cd server && CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "-s -w" -o ../$(DIST)/chat-server-linux-arm64 .

# Gói cài đặt cho máy chủ Linux: file chạy + script cài + unit systemd
# -> dist/chat-server-linux-amd64.tar.gz (giải nén rồi chạy: sudo ./install.sh)
server-bundle: server-linux
	rm -rf $(DIST)/bundle && mkdir -p $(DIST)/bundle/chat-server
	cp $(DIST)/chat-server-linux-amd64 $(DIST)/bundle/chat-server/chat-server
	cp deploy/install.sh deploy/chat-server.service deploy/chat-server.env $(DIST)/bundle/chat-server/
	chmod +x $(DIST)/bundle/chat-server/install.sh $(DIST)/bundle/chat-server/chat-server
	COPYFILE_DISABLE=1 tar -C $(DIST)/bundle -czf $(DIST)/chat-server-linux-amd64.tar.gz chat-server
	rm -rf $(DIST)/bundle

server-windows:
	cd server && CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o ../$(DIST)/chat-server-windows-amd64.exe .

# Windows 11 trên ARM (vd. máy ảo VMware Fusion/Parallels trên Mac chip Apple, Surface Pro X)
server-windows-arm64:
	cd server && CGO_ENABLED=0 GOOS=windows GOARCH=arm64 go build -trimpath -ldflags "-s -w" -o ../$(DIST)/chat-server-windows-arm64.exe .

run-server:
	cd server && go run . -addr :8443 -data ./data

# ---------- client desktop ----------
client:
	cd client && wails build -clean $(CLIENT_LDFLAGS)

# Bản macOS chạy được cả Intel lẫn Apple Silicon, nén sẵn để phát
# -> dist/ChatNoiBo-macos-universal.zip
client-mac-universal:
	cd client && wails build -clean -platform darwin/universal $(CLIENT_LDFLAGS)
	mkdir -p $(DIST)
	rm -f $(DIST)/ChatNoiBo-macos-universal.zip
	ditto -c -k --sequesterRsrc --keepParent "client/build/bin/Chat nội bộ.app" $(DIST)/ChatNoiBo-macos-universal.zip

client-windows:
	cd client && wails build -platform windows/amd64 -skipbindings $(CLIENT_LDFLAGS)

# Bộ cài NSIS cho Windows (cần cài makensis)
client-windows-installer:
	cd client && wails build -platform windows/amd64 -nsis $(CLIENT_LDFLAGS)

# Client cho Windows 11 ARM -> client/build/bin/ChatNoiBo-arm64.exe
client-windows-arm64:
	cd client && wails build -platform windows/arm64 -skipbindings -o ChatNoiBo-arm64.exe $(CLIENT_LDFLAGS)

# Bộ cài NSIS cho Windows 11 ARM (cần cài makensis)
client-windows-arm64-installer:
	cd client && wails build -platform windows/arm64 -nsis $(CLIENT_LDFLAGS)

dev:
	cd client && wails dev

# ---------- kiểm thử ----------
test:
	go vet ./server/... ./client/... ./shared/...
	go test -race ./server/... ./client/internal/... ./shared/...
	cd client/frontend && npx tsc --noEmit

clean:
	rm -rf $(DIST) client/build/bin
