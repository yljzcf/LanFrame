//go:build !darwin && !windows

package platform

func SystemProxy() Proxy { return Proxy{} }
