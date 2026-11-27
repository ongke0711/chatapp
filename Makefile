# Yêu cầu: Go 1.26+, Node.js 20+, Wails CLI v2 (go install github.com/wailsapp/wails/v2/cmd/wails@latest)
DIST := dist

.PHONY: all server server-linux server-windows client client-windows dev run-server test clean

all: server-linux server-windows client client-windows

# ---------- server (1 file chạy, không cần CGO) ----------
server:
	cd server && go build -trimpath -ldflags "-s -w" -o ../$(DIST)/chat-server .

server-linux:
	cd server && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o ../$(DIST)/chat-server-linux-amd64 .

server-windows:
	cd server && CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o ../$(DIST)/chat-server-windows-amd64.exe .

run-server:
	cd server && go run . -addr :8443 -data ./data

# ---------- client desktop ----------
client:
	cd client && wails build -clean

client-windows:
	cd client && wails build -platform windows/amd64 -skipbindings

# Bộ cài NSIS cho Windows (cần cài makensis)
client-windows-installer:
	cd client && wails build -platform windows/amd64 -nsis

dev:
	cd client && wails dev

# ---------- kiểm thử ----------
test:
	go vet ./server/... ./client/... ./shared/...
	go test -race ./server/... ./client/internal/... ./shared/...
	cd client/frontend && npx tsc --noEmit

clean:
	rm -rf $(DIST) client/build/bin
