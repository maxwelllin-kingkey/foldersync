// Package index keeps a synced folder's entries: what each file is (its
// content root), which device changed it last and how its versions relate
// (version vectors), and decides what to do when another device's entry
// differs (docs/FOLDER_SYNC.md §4.4).
package index

// Version is a version vector: how many changes each device has made to an entry.
type Version map[string]uint64

// Order is how two versions relate.
type Order int

const (
	Equal Order = iota
	// Newer: the first version has seen everything the second has, and more.
	Newer
	// Older: the second version has seen everything the first has, and more.
	Older
	// Concurrent: each has changes the other has not seen.
	Concurrent
)

// Compare relates a to b.
func Compare(a, b Version) Order {
	aAhead, bAhead := false, false
	for device, count := range a {
		if count > b[device] {
			aAhead = true
		}
	}
	for device, count := range b {
		if count > a[device] {
			bAhead = true
		}
	}
	switch {
	case aAhead && bAhead:
		return Concurrent
	case aAhead:
		return Newer
	case bAhead:
		return Older
	default:
		return Equal
	}
}

// Merge is the least version that has seen both.
func Merge(a, b Version) Version {
	merged := Version{}
	for device, count := range a {
		merged[device] = count
	}
	for device, count := range b {
		if count > merged[device] {
			merged[device] = count
		}
	}
	return merged
}

// Bump is v with device's count one higher: a change made on device.
func Bump(v Version, device string) Version {
	next := Merge(v, nil)
	next[device]++
	return next
}

// Clone copies v.
func (v Version) Clone() Version { return Merge(v, nil) }
