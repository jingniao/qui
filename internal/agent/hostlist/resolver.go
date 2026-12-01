// Package hostlist resolves and caches domains from the server-wide egress
// destination list so the host-network helper can populate its nftables sets
// without blocking publish or heartbeat paths.
package hostlist

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"proxycontrol/internal/platform/vault"
)

// RefreshInterval is how often the Agent re-resolves server destination list
// domains.
const RefreshInterval = 5 * time.Minute

// Retention is how long a resolved IP stays in the nftables set after it was
// last returned by DNS, allowing rotating CDN answers to accumulate.
const Retention = 30 * time.Minute

// lookupTimeout bounds a single domain lookup inside Refresh.
const lookupTimeout = 10 * time.Second

// LookupFunc resolves one domain to its IPv4 and IPv6 addresses.
type LookupFunc func(ctx context.Context, host string) ([]netip.Addr, error)

func defaultLookup(ctx context.Context, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}

type cacheFile struct {
	Entries map[string]*entry `json:"entries"`
}

type entry struct {
	Addresses    map[string]time.Time `json:"addresses,omitempty"`
	EverResolved bool                 `json:"ever_resolved,omitempty"`
	LastFailed   bool                 `json:"last_failed,omitempty"`
}

// Resolver caches DNS results per domain, retains recently seen addresses for
// Retention, and persists the cache to disk so restarts reuse the last known
// addresses immediately.
type Resolver struct {
	cachePath string
	lookup    LookupFunc
	now       func() time.Time
	mu        sync.Mutex
	entries   map[string]*entry
}

// NewResolver loads an existing cache file if present. A missing file starts
// empty; a corrupt or unreadable file returns an error.
func NewResolver(cachePath string, lookup LookupFunc) (*Resolver, error) {
	if lookup == nil {
		lookup = defaultLookup
	}
	r := &Resolver{
		cachePath: cachePath,
		lookup:    lookup,
		now:       time.Now,
		entries:   make(map[string]*entry),
	}
	if cachePath == "" {
		return r, nil
	}
	data, err := os.ReadFile(cachePath)
	if errors.Is(err, fs.ErrNotExist) {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	var cached cacheFile
	if err := json.Unmarshal(data, &cached); err != nil {
		return nil, fmt.Errorf("invalid host list cache %s: %w", cachePath, err)
	}
	for domain, item := range cached.Entries {
		if item == nil {
			continue
		}
		if item.Addresses == nil {
			item.Addresses = make(map[string]time.Time)
		}
		r.entries[domain] = item
	}
	return r, nil
}

// Refresh resolves every domain in domains, updates last-seen timestamps, drops
// domains removed from the list and addresses older than Retention, and writes
// the cache atomically. Individual lookup failures are recorded per domain and
// reported via Snapshot rather than returned as errors.
func (r *Resolver) Refresh(ctx context.Context, domains []string) error {
	wanted := make(map[string]bool, len(domains))
	unique := make([]string, 0, len(domains))
	for _, domain := range domains {
		if wanted[domain] {
			continue
		}
		wanted[domain] = true
		unique = append(unique, domain)
	}
	sort.Strings(unique)

	type outcome struct {
		addrs []string
		err   error
	}
	results := make(map[string]outcome, len(unique))
	for _, domain := range unique {
		if err := ctx.Err(); err != nil {
			return err
		}
		lookupCtx, cancel := context.WithTimeout(ctx, lookupTimeout)
		resolved, err := r.lookup(lookupCtx, domain)
		cancel()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			results[domain] = outcome{err: err}
			continue
		}
		addrs := make([]string, 0, len(resolved))
		for _, addr := range resolved {
			if !addr.IsValid() {
				continue
			}
			addrs = append(addrs, addr.Unmap().WithZone("").String())
		}
		results[domain] = outcome{addrs: addrs}
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	cutoff := now.Add(-Retention)
	for domain := range r.entries {
		if !wanted[domain] {
			delete(r.entries, domain)
		}
	}
	for _, domain := range unique {
		item := r.entries[domain]
		if item == nil {
			item = &entry{Addresses: make(map[string]time.Time)}
			r.entries[domain] = item
		}
		res := results[domain]
		if res.err == nil {
			item.EverResolved = true
			item.LastFailed = false
			for _, ip := range res.addrs {
				item.Addresses[ip] = now
			}
		} else {
			item.LastFailed = true
		}
		for ip, seenAt := range item.Addresses {
			if seenAt.Before(cutoff) {
				delete(item.Addresses, ip)
			}
		}
	}
	if r.cachePath == "" {
		return nil
	}
	return r.saveLocked()
}

// Snapshot returns the currently retained IPv4 and IPv6 addresses for domains
// without performing any DNS lookups. Domains that have never resolved are
// listed in pending; domains that resolved before but failed their most recent
// lookup are listed in failed. All returned slices are deduplicated and sorted.
func (r *Resolver) Snapshot(domains []string) (v4, v6 []string, pending, failed []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	cutoff := now.Add(-Retention)
	seenDomains := make(map[string]bool, len(domains))
	seenV4 := map[string]bool{}
	seenV6 := map[string]bool{}
	for _, domain := range domains {
		if seenDomains[domain] {
			continue
		}
		seenDomains[domain] = true
		item, ok := r.entries[domain]
		if !ok || !item.EverResolved {
			pending = append(pending, domain)
			continue
		}
		for raw, seenAt := range item.Addresses {
			if seenAt.Before(cutoff) {
				continue
			}
			addr, err := netip.ParseAddr(raw)
			if err != nil {
				continue
			}
			addr = addr.Unmap().WithZone("")
			if addr.Is4() {
				seenV4[addr.String()] = true
			} else {
				seenV6[addr.String()] = true
			}
		}
		if item.LastFailed {
			failed = append(failed, domain)
		}
	}
	if len(seenV4) > 0 {
		v4 = make([]string, 0, len(seenV4))
		for ip := range seenV4 {
			v4 = append(v4, ip)
		}
		sort.Strings(v4)
	}
	if len(seenV6) > 0 {
		v6 = make([]string, 0, len(seenV6))
		for ip := range seenV6 {
			v6 = append(v6, ip)
		}
		sort.Strings(v6)
	}
	sort.Strings(pending)
	sort.Strings(failed)
	return v4, v6, pending, failed
}

func (r *Resolver) saveLocked() error {
	data, err := json.Marshal(cacheFile{Entries: r.entries})
	if err != nil {
		return err
	}
	return writeAtomic(r.cachePath, append(data, '\n'))
}

// writeAtomic replaces path via a hidden temporary file so it never matches
// watchers on the helper directory.
func writeAtomic(path string, data []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	temporary := file.Name()
	defer os.Remove(temporary)
	if err := file.Chmod(0600); err != nil {
		file.Close()
		return err
	}
	if _, err := file.Write(data); err != nil {
		file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := os.Rename(temporary, path); err != nil {
		return err
	}
	return vault.SyncDir(filepath.Dir(path))
}
