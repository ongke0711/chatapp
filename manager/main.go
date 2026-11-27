// QuanLyMayChu: ứng dụng Windows có giao diện để cài đặt, bật/tắt, sao lưu và gỡ
// máy chủ Chat nội bộ. Đặt cạnh chat-server.exe trong gói cài; tự xin quyền Administrator.
package main

import (
	"embed"
	"log"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	app := NewApp()
	err := wails.Run(&options.App{
		Title:            "Quản lý máy chủ Chat nội bộ",
		Width:            900,
		Height:           680,
		MinWidth:         760,
		MinHeight:        560,
		AssetServer:      &assetserver.Options{Assets: assets},
		BackgroundColour: &options.RGBA{R: 11, G: 21, B: 48, A: 1},
		OnStartup:        app.startup,
		Bind:             []interface{}{app},
		Windows:          &windows.Options{Theme: windows.Light},
	})
	if err != nil {
		log.Fatal(err)
	}
}
