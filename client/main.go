package main

import (
	"embed"
	"log"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/mac"
)

//go:embed all:frontend/dist
var assets embed.FS

// defaultServerURL được nhúng lúc build để màn hình đăng nhập điền sẵn địa chỉ máy chủ:
//
//	make client SERVER_URL=https://chat.congty.local:8443
//
// Địa chỉ đã lưu trong config.json (sau lần đăng nhập đầu) được ưu tiên hơn.
var defaultServerURL string

func main() {
	app := NewApp()

	err := wails.Run(&options.App{
		Title:     "Gửi tin nhắn nội bộ",
		Width:     1100,
		Height:    720,
		MinWidth:  720,
		MinHeight: 480,
		AssetServer: &assetserver.Options{
			Assets:  assets,
			Handler: app.attachmentHandler(), // phục vụ /attach/{id} (xem trước ảnh) và /avatar/{userId}
		},
		BackgroundColour: &options.RGBA{R: 255, G: 255, B: 255, A: 1},
		OnStartup:        app.startup,
		OnShutdown:       app.shutdown,
		DragAndDrop: &options.DragAndDrop{
			EnableFileDrop:     true, // kéo-thả file vào cửa sổ để đính kèm
			DisableWebViewDrop: true,
		},
		Bind: []interface{}{app},
		Mac: &mac.Options{
			About: &mac.AboutInfo{Title: "Gửi tin nhắn nội bộ", Message: "Ứng dụng chat nội bộ công ty"},
		},
	})
	if err != nil {
		log.Fatal(err)
	}
}
