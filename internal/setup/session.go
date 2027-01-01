package setup

import (
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"time"
)

type aclEntry struct{ perms, path string }

// sessionACLs lists the least access needed to find and use Hyprland's sockets:
// traverse the runtime directory, list instances, and connect.
func sessionACLs(runtimeDir string) []aclEntry {
	socks, _ := filepath.Glob(filepath.Join(runtimeDir, "hypr", "*", ".socket.sock"))
	if len(socks) == 0 {
		return nil
	}
	acls := []aclEntry{
		{"x", runtimeDir},
		{"rx", filepath.Join(runtimeDir, "hypr")},
	}
	for _, sock := range socks {
		acls = append(acls, aclEntry{"x", filepath.Dir(sock)}, aclEntry{"rw", sock})
	}
	return acls
}

func currentRuntimeDir() string {
	if dir := os.Getenv("XDG_RUNTIME_DIR"); dir != "" {
		return dir
	}
	return fmt.Sprintf("/run/user/%d", os.Getuid())
}

// GrantSession lets the daemon reach the calling user's Hyprland. It waits up to
// timeout for Hyprland to start and reports whether a session was found.
func GrantSession(timeout time.Duration) (bool, error) {
	if os.Geteuid() == 0 {
		return false, errors.New("run this as your desktop user, not root")
	}
	if _, err := user.Lookup(serviceUser); err != nil {
		return false, fmt.Errorf("the %s user does not exist; run: sudo quill install", serviceUser)
	}

	deadline := time.Now().Add(timeout)
	for {
		if acls := sessionACLs(currentRuntimeDir()); acls != nil {
			return true, grant(acls, serviceUser)
		}
		if time.Now().After(deadline) {
			return false, nil
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// RevokeSession undoes GrantSession.
func RevokeSession() error {
	dir := currentRuntimeDir()
	// The runtime directory's entry must go even if Hyprland has already exited.
	paths := []string{dir}
	for _, acl := range sessionACLs(dir) {
		if acl.path != dir {
			paths = append(paths, acl.path)
		}
	}
	return revoke(paths, serviceUser)
}

func grant(acls []aclEntry, username string) error {
	for _, acl := range acls {
		if err := runCommand("setfacl", "-m", "u:"+username+":"+acl.perms, acl.path); err != nil {
			return err
		}
	}
	return nil
}

func revoke(paths []string, username string) error {
	var errs []error
	for _, p := range paths {
		errs = append(errs, runCommand("setfacl", "-x", "u:"+username, p))
	}
	return errors.Join(errs...)
}
