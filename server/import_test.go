package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// Tài khoản tạo từ CSV phải đổi mật khẩu ở lần đăng nhập đầu, vì file mẫu
// nhan-vien.csv (mật khẩu công khai trên GitHub) nằm sẵn trong gói cài.
func TestImportCSVRequiresPasswordChange(t *testing.T) {
	dir := t.TempDir()
	csvPath := filepath.Join(dir, "nv.csv")
	if err := os.WriteFile(csvPath, []byte("username,ten,mat_khau\nlan,Lan,DoiMatKhau1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(dir, "data")
	if err := importCSV([]string{"-csv", csvPath, "-data", data}); err != nil {
		t.Fatal(err)
	}
	st, err := openStore(data)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	u, _, _, err := st.UserCredentials(context.Background(), "lan")
	if err != nil {
		t.Fatal(err)
	}
	if !u.MustChangePassword {
		t.Fatal("tài khoản import từ CSV phải có MustChangePassword = true")
	}
}
