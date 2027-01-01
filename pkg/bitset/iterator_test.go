package bitset

import (
	"testing"
)

func TestIter_Next(t *testing.T) {
	bs := New(16)
	var (
		set1 int64 = 4
		set2 int64 = 6
	)
	bs.Set(set1)
	bs.Set(set2)

	iter := bs.Iter(true)
	if iter.Offset() != set1 {
		t.Errorf("Iter.Offset() = %d want %d", iter.Offset(), set1)
	}
	iter = iter.Next()
	if iter.Offset() != set2 {
		t.Errorf("Iter.Offset = %d want %d", iter.Offset(), set2)
	}

	bs.Reset()
	iter = bs.Iter(true)
	if iter != nil {
		t.Error("Iter() not right")
	}

	iter = bs.Iter(false)
	if iter.Offset() != 0 {
		t.Errorf("Iter.Offset = %d want %d", iter.Offset(), 0)
	}
}
