//go:build !linux && !darwin && !freebsd && !netbsd && !openbsd && !windows

package sysutil

import (
	"log"
	"runtime"
)

func fallbackRestartService() error {
	log.Printf("Automatic in-place restart is not available on %s; please restart the service via your service manager", runtime.GOOS)
	return nil
}
