//go:build !darwin && !windows

package platform

import "context"

func ShowError(title, msg string) {}

func Ask(ctx context.Context, title, msg, ok, later string) bool { return false }
