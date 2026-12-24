package provider

import (
	"context"
	"errors"
	"net/netip"
	"sync"
)

// Owner is who runs a network. That doesn't say where its routers are: big
// networks are in many countries under one name.
type Owner struct {
	Name   string `json:"name,omitempty"`
	ASN    string `json:"asn,omitempty"`    // Its number.
	Prefix string `json:"prefix,omitempty"` // The block the address is in.
}

// Owners looks up who runs the networks of some addresses, the same way as the
// provider's name. The ones nobody knows are left out.
func Owners(ctx context.Context, addrs []netip.Addr) (map[netip.Addr]Owner, error) {
	return owners(ctx, source, addrs)
}

func owners(ctx context.Context, source string, addrs []netip.Addr) (map[netip.Addr]Owner, error) {
	// Addresses next to each other have the same owner, and are one question.
	blocks := map[netip.Prefix]*Owner{}
	block := func(a netip.Addr) netip.Prefix { p, _ := a.Prefix(24); return p }
	for _, a := range addrs {
		if a.Is4() {
			blocks[block(a)] = &Owner{}
		}
	}
	names := map[string]string{}
	var mu sync.Mutex
	var errs []error
	failed := func(err error) {
		if err != nil && !errors.Is(err, errNothing) {
			mu.Lock()
			errs = append(errs, err)
			mu.Unlock()
		}
	}
	var wg sync.WaitGroup
	for p, o := range blocks {
		wg.Go(func() {
			var err error
			o.ASN, o.Prefix, err = origin(ctx, source, p.Addr())
			failed(err)
		})
	}
	wg.Wait()
	for _, o := range blocks {
		if o.ASN != "" {
			names[o.ASN] = ""
		}
	}
	numbers := make([]string, 0, len(names))
	for n := range names {
		numbers = append(numbers, n)
	}
	for _, n := range numbers {
		wg.Go(func() {
			name, err := nameOf(ctx, source, n)
			failed(err)
			mu.Lock()
			names[n] = name
			mu.Unlock()
		})
	}
	wg.Wait()
	found := map[netip.Addr]Owner{}
	for _, a := range addrs {
		if !a.Is4() {
			continue
		}
		if o := *blocks[block(a)]; o.ASN != "" {
			o.Name = names[o.ASN]
			found[a] = o
		}
	}
	return found, errors.Join(errs...)
}
