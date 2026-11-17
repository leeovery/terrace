package record

import "syscall"

// bootID is the kernel's id of this boot, empty where it can't be read.
func bootID() string {
	id, err := syscall.Sysctl("kern.bootsessionuuid")
	if err != nil {
		return ""
	}
	return id
}
