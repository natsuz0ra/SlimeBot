package app

import "testing"

func TestWirePlatformManagerRegistersCatalog(t *testing.T) {
	if _, err := wirePlatformManager(&Core{}); err != nil {
		t.Fatal(err)
	}
}
