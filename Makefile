# Yêu cầu: Go 1.26+, Node.js 20+, Wails CLI v2 (go install github.com/wailsapp/wails/v2/cmd/wails@latest)
DIST := dist

# makensis tự build (không có Homebrew) nằm ở ~/.local/bin, xem README mục "Bộ cài Windows".
export PATH := $(HOME)/.local/bin:$(PATH)

# Địa chỉ máy chủ điền sẵn ở màn hình đăng nhập, ví dụ:
#   make client-mac-universal client-windows-installer SERVER_URL=https://chat.congty.local:8443
SERVER_URL ?=
CLIENT_LDFLAGS := -ldflags "-X main.defaultServerURL=$(SERVER_URL)"

.PHONY: all server server-linux server-linux-arm64 server-windows server-windows-arm64 server-bundle \
	server-windows-package server-windows-arm64-package \
	client client-mac-universal client-windows client-windows-installer \
	client-windows-arm64 client-windows-arm64-installer client-windows-package release dev run-server test clean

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
	rm -rf $(DIST)/bundle $(DIST)/chat-server-linux-amd64

server-windows:
	cd server && CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o ../$(DIST)/chat-server-windows-amd64.exe .

# Windows 11 trên ARM (vd. máy ảo VMware Fusion/Parallels trên Mac chip Apple, Surface Pro X)
server-windows-arm64:
	cd server && CGO_ENABLED=0 GOOS=windows GOARCH=arm64 go build -trimpath -ldflags "-s -w" -o ../$(DIST)/chat-server-windows-arm64.exe .

# Gói cài server cho Windows: giải nén rồi nhấp đúp cai-dat.bat
# -> dist/chat-server-windows-amd64.zip, dist/chat-server-windows-arm64.zip
server-windows-package: server-windows
	$(call win_package,amd64)

server-windows-arm64-package: server-windows-arm64
	$(call win_package,arm64)

# win_package(arch): build trình quản lý có giao diện (manager/, QuanLyMayChu.exe), chép cùng exe + deploy/windows (.bat/.ps1 vào du-phong-bat/: cách cài cũ không có giao diện) vào thư mục tạm dist/pkg-<arch>/, nén zip rồi xoá thư mục tạm;
# file văn bản đổi sang CRLF, .ps1/.csv/.txt thêm BOM UTF-8 để PowerShell 5.1, Notepad,
# Excel đọc đúng tiếng Việt.
define win_package
	cd manager && wails build -platform windows/$(1) -skipbindings -o QuanLyMayChu-$(1).exe
	mkdir -p $(DIST)/pkg-$(1)/chat-server-windows-$(1)/du-phong-bat
	cp -f $(DIST)/chat-server-windows-$(1).exe $(DIST)/pkg-$(1)/chat-server-windows-$(1)/chat-server.exe
	cp -f manager/build/bin/QuanLyMayChu-$(1).exe $(DIST)/pkg-$(1)/chat-server-windows-$(1)/QuanLyMayChu.exe
	for f in deploy/windows/*; do \
		case $$f in *.bat|*.ps1) sub=du-phong-bat/;; *) sub=;; esac; \
		out=$(DIST)/pkg-$(1)/chat-server-windows-$(1)/$$sub$$(basename $$f); \
		case $$f in *.ps1|*.csv|*.txt) bom=1;; *) bom=0;; esac; \
		perl -pe 'BEGIN{binmode STDOUT; print "\xEF\xBB\xBF" if '$$bom' } s/^\xEF\xBB\xBF// if $$. == 1; s/\r?\n/\r\n/' $$f > $$out; \
	done
	rm -f $(DIST)/chat-server-windows-$(1).zip
	cd $(DIST)/pkg-$(1) && COPYFILE_DISABLE=1 zip -qrX ../chat-server-windows-$(1).zip chat-server-windows-$(1)
	rm -rf $(DIST)/pkg-$(1) $(DIST)/chat-server-windows-$(1).exe
	@echo "Đã tạo $(DIST)/chat-server-windows-$(1).zip"
endef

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

# Client Windows nén zip để phát (không cần makensis): giải nén rồi chạy ChatNoiBo.exe
# -> dist/ChatNoiBo-windows-amd64.zip, dist/ChatNoiBo-windows-arm64.zip
client-windows-package: client-windows client-windows-arm64
	mkdir -p $(DIST)
	rm -f $(DIST)/ChatNoiBo-windows-amd64.zip $(DIST)/ChatNoiBo-windows-arm64.zip
	cd client/build/bin && zip -qX ../../../$(DIST)/ChatNoiBo-windows-amd64.zip ChatNoiBo.exe
	cd client/build/bin && cp ChatNoiBo-arm64.exe ChatNoiBo.exe.arm64 && mkdir -p arm64 && mv ChatNoiBo.exe.arm64 arm64/ChatNoiBo.exe \
		&& cd arm64 && zip -qX ../../../../$(DIST)/ChatNoiBo-windows-arm64.zip ChatNoiBo.exe && cd .. && rm -rf arm64
	@echo "Đã tạo $(DIST)/ChatNoiBo-windows-amd64.zip và $(DIST)/ChatNoiBo-windows-arm64.zip"

# Bộ cài NSIS cho Windows (cần cài makensis) -> dist/ChatNoiBo-windows-amd64-installer.exe
client-windows-installer:
	cd client && wails build -platform windows/amd64 -nsis $(CLIENT_LDFLAGS)
	mkdir -p $(DIST) && cp "client/build/bin/Chat nội bộ-amd64-installer.exe" $(DIST)/ChatNoiBo-windows-amd64-installer.exe

# Client cho Windows 11 ARM -> client/build/bin/ChatNoiBo-arm64.exe
client-windows-arm64:
	cd client && wails build -platform windows/arm64 -skipbindings -o ChatNoiBo-arm64.exe $(CLIENT_LDFLAGS)

# Bộ cài NSIS cho Windows 11 ARM (cần cài makensis) -> dist/ChatNoiBo-windows-arm64-installer.exe
client-windows-arm64-installer:
	cd client && wails build -platform windows/arm64 -nsis $(CLIENT_LDFLAGS)
	mkdir -p $(DIST) && cp "client/build/bin/Chat nội bộ-arm64-installer.exe" $(DIST)/ChatNoiBo-windows-arm64-installer.exe

# Mọi gói phát hành vào dist/: server Windows (x64, ARM64), Linux, client macOS universal, client Windows (x64, ARM64).
release: server-windows-package server-windows-arm64-package server-bundle client-mac-universal client-windows-package
	@ls -lh $(DIST)

dev:
	cd client && wails dev

# ---------- kiểm thử ----------
test:
	go vet ./server/... ./client/... ./shared/... ./manager/...
	go test -race ./server/... ./client ./client/internal/... ./shared/... ./manager/internal/...
	cd client/frontend && npx tsc --noEmit

clean:
	rm -rf $(DIST) client/build/bin manager/build/bin
