package bitset

import "sync"

// BitSet is thread-safe; Set/Test/Count may be called concurrently.
type BitSet struct {
	mu     sync.Mutex
	length int64
	data   []byte
}

// New create BitSet
func New(length int64) *BitSet {
	size := length / 8
	if length%8 != 0 {
		size++
	}
	return &BitSet{
		length: length,
		data:   make([]byte, size),
	}
}

// Length return bitset size
func (bs *BitSet) Length() int64 {
	bs.mu.Lock()
	defer bs.mu.Unlock()
	return bs.length
}

// Count return num of bit is 1
func (bs *BitSet) Count() int64 {
	bs.mu.Lock()
	defer bs.mu.Unlock()
	var count int64
	for i := range bs.data {
		var validBits int64 = 8
		if int64(i) == bs.length/8 && bs.length%8 != 0 {
			validBits = bs.length % 8
		}
		if bs.data[i] == 0xff {
			count += validBits
			continue
		}
		for j := 0; int64(j) < validBits; j++ {
			if bs.data[i]&(0x01<<uint(j)) != 0x00 {
				count++
			}
		}
	}
	return count
}

// Set set bit to 1
func (bs *BitSet) Set(offset int64) {
	bs.mu.Lock()
	defer bs.mu.Unlock()
	if offset < 0 {
		return
	}
	// increase
	if offset >= bs.length {
		bs.length = offset + 1
		size := bs.length / 8
		if bs.length%8 != 0 {
			size++
		}
		if int(size) > len(bs.data) {
			bs.data = append(bs.data, make([]byte, int(size)-len(bs.data))...)
		}
	}
	bs.data[offset/8] |= (0x01 << uint(offset%8))
}

// Unset set bit to 0
func (bs *BitSet) Unset(offset int64) {
	bs.mu.Lock()
	defer bs.mu.Unlock()
	if offset < 0 || offset >= bs.length {
		return
	}
	bs.data[offset/8] &^= (0x01 << uint(offset%8))
}

// Flip reverse bit
func (bs *BitSet) Flip(offset int64) {
	bs.mu.Lock()
	defer bs.mu.Unlock()
	if offset < 0 || offset >= bs.length {
		return
	}
	bs.data[offset/8] ^= (0x01 << uint(offset%8))
}

// Test test bit is 1
func (bs *BitSet) Test(offset int64) bool {
	bs.mu.Lock()
	defer bs.mu.Unlock()
	if offset < 0 || offset >= bs.length {
		return false
	}
	return bs.data[offset/8]&(0x01<<uint(offset%8)) != 0x00
}

// Reset reset all bit to 0
func (bs *BitSet) Reset() {
	bs.mu.Lock()
	defer bs.mu.Unlock()
	for i := range bs.data {
		bs.data[i] = 0x00
	}
}

// Clear reset all bit to 0
func (bs *BitSet) Clear() {
	bs.Reset()
}

// Data returns a copy of the underlying raw bit data.
func (bs *BitSet) Data() []byte {
	bs.mu.Lock()
	defer bs.mu.Unlock()
	out := make([]byte, len(bs.data))
	copy(out, bs.data)
	return out
}

// NewFromData creates a BitSet with the given bit length from raw bit data
// produced by Data. Extra bytes in data are ignored; missing bytes are zero.
func NewFromData(length int64, data []byte) *BitSet {
	bs := New(length)
	if len(data) == 0 {
		return bs
	}
	n := len(bs.data)
	if n > len(data) {
		n = len(data)
	}
	copy(bs.data[:n], data[:n])
	return bs
}

// MaxSet returns the highest set bit index, or -1 if no bit is set.
func (bs *BitSet) MaxSet() int64 {
	bs.mu.Lock()
	defer bs.mu.Unlock()
	for i := len(bs.data) - 1; i >= 0; i-- {
		if bs.data[i] == 0x00 {
			continue
		}
		for j := 7; j >= 0; j-- {
			if bs.data[i]&(0x01<<uint(j)) != 0x00 {
				return int64(i)*8 + int64(j)
			}
		}
	}
	return -1
}
