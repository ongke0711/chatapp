package ops

import (
	"os/exec"
)

// ExecRunner chạy chương trình thật (ẩn cửa sổ console trên Windows).
type ExecRunner struct{}

func (ExecRunner) Run(name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	hideWindow(cmd)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// Start chạy tách rời, không chờ (dùng cho lệnh dọn dẹp sau khi thoát).
func (ExecRunner) Start(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	hideWindow(cmd)
	return cmd.Start()
}
