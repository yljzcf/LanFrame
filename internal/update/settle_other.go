//go:build !darwin

package update

import "errors"

// Settle 只有 Mac 上用得到，见 settle_darwin.go。
func Settle(version string, args []string) error {
	return errors.New("这个系统不用装进“应用程序”")
}
