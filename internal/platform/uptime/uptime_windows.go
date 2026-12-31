package uptime

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

func bootID() string {
	// SYSTEM_BOOT_ENVIRONMENT_INFORMATION identifies a boot independently
	// of clock adjustments. Only the identifier is needed.
	var info struct {
		ID           windows.GUID
		FirmwareType uint32
		BootFlags    uint64
	}
	if err := windows.NtQuerySystemInformation(windows.SystemBootEnvironmentInformation,
		unsafe.Pointer(&info), uint32(unsafe.Sizeof(info)), nil); err != nil || info.ID == (windows.GUID{}) {
		return ""
	}
	return info.ID.String()
}

func uptimeMillis() (int64, error) {
	return windows.DurationSinceBoot().Milliseconds(), nil
}
