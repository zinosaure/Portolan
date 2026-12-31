//go:build testsites

package main

import (
	"net/netip"
	"time"
)

// For ../android/test only, where the site is on a private address.
func init() {
	pairingLife = time.Hour // the code is shown to the camera of the emulator before it starts
	allowedAddress = func(netip.Addr) bool { return true }
	kDriveAPI = env("PORTOLAN_KDRIVE", kDriveAPI)
}
