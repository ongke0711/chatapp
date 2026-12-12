// Package config lưu cấu hình client (địa chỉ server, token phiên) vào
// thư mục cấu hình của người dùng.
package config

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

type Config struct {
	ServerURL string `json:"serverUrl"`
	Username  string `json:"username"`
	Token     string `json:"token,omitempty"`
	// CAFile: chứng chỉ CA nội bộ (PEM) nếu server dùng HTTPS với CA riêng.
	CAFile string `json:"caFile,omitempty"`
	// Pins: mã xác nhận chứng chỉ (tự ký) người dùng đã tin, theo host:cổng.
	Pins map[string]string `json:"pins,omitempty"`
}

// Dir trả về thư mục cấu hình. Biến môi trường CHATAPP_PROFILE cho phép
// chạy nhiều tài khoản trên cùng một máy (tiện khi kiểm thử).
func Dir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	name := "chatapp"
	if p := os.Getenv("CHATAPP_PROFILE"); p != "" {
		name += "-" + filepath.Base(p)
	}
	return filepath.Join(base, name), nil
}

func path() (string, error) {
	d, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "config.json"), nil
}

func Load() (Config, error) {
	var c Config
	p, err := path()
	if err != nil {
		return c, err
	}
	b, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	return c, json.Unmarshal(b, &c)
}

// Save ghi cấu hình (quyền 0600 vì chứa token phiên).
func Save(c Config) error {
	p, err := path()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}
