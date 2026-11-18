package machine_test

import (
	"regexp"
	"syscall"
	"testing"

	"github.com/leeovery/terrace/internal/machine"
	"github.com/leeovery/terrace/internal/testguard"
)

func TestMain(m *testing.M) { testguard.Main(m) }

// This Mac has a boot the system names, the same for as long as it runs,
// and a hardware id, which isn't the kernel's build id that looks like one.
func TestThisMacHasABootThatHoldsAndItsHardwaresID(t *testing.T) {
	first, err := machine.This()
	if err != nil {
		t.Fatalf("This() error = %v", err)
	}
	again, err := machine.This()
	if err != nil {
		t.Fatal(err)
	}

	if first.Boot == "" || again != first {
		t.Errorf("This() = %+v, then %+v, want one boot, named", first, again)
	}
	uuid := regexp.MustCompile(`^[0-9A-F]{8}-[0-9A-F]{4}-[0-9A-F]{4}-[0-9A-F]{4}-[0-9A-F]{12}$`)
	kernel, _ := syscall.Sysctl("kern.uuid")
	if !uuid.MatchString(first.Machine) || first.Machine == kernel || first.Machine == "00000000-0000-0000-0000-000000000000" {
		t.Errorf("This().Machine = %q, want the hardware's UUID, not the kernel's, %s, nor zero", first.Machine, kernel)
	}
}
