//go:build !windows

package main

import "os"

func runDesktopTun(args []string) error {
	os.Setenv("PATH", "/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin")
	return serveTun(args, os.Stdin, os.Stdout)
}
