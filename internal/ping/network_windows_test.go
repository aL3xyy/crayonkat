package ping

import (
	"sync"
	"testing"

	"golang.org/x/sys/windows"
)

// It asks the real Windows, from many threads at once. What the network is called
// is nobody's business, so a failure doesn't print it.
func TestNetworkName(t *testing.T) {
	if got := networkName(windows.GUID{Data1: 1}); got != "" {
		t.Error("an adapter that doesn't exist has a network")
	}
	var adapter windows.MibIfRow2
	if err := windows.GetBestInterfaceEx(&windows.SockaddrInet4{Addr: [4]byte{1, 1, 1, 1}}, &adapter.InterfaceIndex); err != nil {
		t.Skip("no network here")
	}
	if err := windows.GetIfEntry2Ex(windows.MibIfEntryNormalWithoutStatistics, &adapter); err != nil {
		t.Fatal(err)
	}
	want := networkName(adapter.InterfaceGuid)
	if want == "" && isCard(adapter) {
		t.Error("no name for the network in use")
	}
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if networkName(adapter.InterfaceGuid) != want {
				t.Error("another name on another thread")
			}
		})
	}
	wg.Wait()
}

func BenchmarkNetworkName(b *testing.B) {
	for b.Loop() {
		networkName(windows.GUID{Data1: 1})
	}
}
