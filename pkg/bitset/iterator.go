package bitset

// Iter ...
type Iter struct {
	bs     *BitSet
	set    bool
	offset int64
}

// Iter iterator of BitSet
// set: set or unset bit to match
// return nil if no available bit matched
func (bs *BitSet) Iter(set bool) *Iter {
	iter := &Iter{
		bs:  bs,
		set: set,
	}
	for ; iter.offset < iter.bs.Length(); iter.offset++ {
		if iter.bs.Test(iter.offset) == iter.set {
			return iter
		}
	}
	return nil
}

// SetIter iterator of BitSet seted bit
// return nil if no available bit matched
func (bs *BitSet) SetIter() *Iter {
	return bs.Iter(true)
}

// UnsetIter iterator of BitSet unsetd bit
// return nil if no available bit matched
func (bs *BitSet) UnsetIter() *Iter {
	return bs.Iter(false)
}

// Next get next set or unset offset
// return nil if reach end
func (iter *Iter) Next() *Iter {
	for iter.offset++; iter.offset < iter.bs.Length(); iter.offset++ {
		if iter.bs.Test(iter.offset) == iter.set {
			return iter
		}
	}
	return nil
}

// Offset return iter offset
func (iter *Iter) Offset() int64 {
	return iter.offset
}
