package bitset

import (
	"testing"
)

func TestBitSet_Count(t *testing.T) {
	type fields struct {
		length int64
		data   []byte
	}
	tests := []struct {
		name   string
		fields fields
		want   int64
	}{
		{
			name: "count all set",
			fields: fields{
				length: 16,
				data:   []byte{0xff, 0xff},
			},
			want: 16,
		}, {
			name: "count some set",
			fields: fields{
				length: 20,
				data:   []byte{0x0f, 0x0f, 0xff},
			},
			want: 12,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			bs := &BitSet{
				length: tt.fields.length,
				data:   tt.fields.data,
			}
			if got := bs.Count(); got != tt.want {
				t.Errorf("BitSet.Count() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestBitSet_Set(t *testing.T) {
	type fields struct {
		length int64
		data   []byte
	}
	type args struct {
		offset int64
	}
	tests := []struct {
		name   string
		fields fields
		args   args
	}{
		{
			name: "set bit",
			fields: fields{
				length: 16,
				data:   []byte{0x00, 0x00},
			},
			args: args{
				offset: 3,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			bs := &BitSet{
				length: tt.fields.length,
				data:   tt.fields.data,
			}
			bs.Set(tt.args.offset)
			if bs.data[0] != 0x08 {
				t.Errorf("BitSet.Set() not work")
			}
		})
	}
}

func TestBitSet_Unset(t *testing.T) {
	type fields struct {
		length int64
		data   []byte
	}
	type args struct {
		offset int64
	}
	tests := []struct {
		name   string
		fields fields
		args   args
	}{
		{
			name: "unset bit",
			fields: fields{
				length: 16,
				data:   []byte{0x08, 0x00},
			},
			args: args{
				offset: 3,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			bs := &BitSet{
				length: tt.fields.length,
				data:   tt.fields.data,
			}
			bs.Unset(tt.args.offset)
			if bs.data[0] != 0x00 {
				t.Errorf("BitSet.Unset() not work")
			}
		})
	}
}

func TestBitSet_Flip(t *testing.T) {
	type fields struct {
		length int64
		data   []byte
	}
	type args struct {
		offset int64
	}
	tests := []struct {
		name   string
		fields fields
		args   args
	}{
		{
			name: "flip bit",
			fields: fields{
				length: 16,
				data:   []byte{0x08, 0x00},
			},
			args: args{
				offset: 3,
			},
		},
		{
			name: "flip bit",
			fields: fields{
				length: 16,
				data:   []byte{0x10, 0x00},
			},
			args: args{
				offset: 4,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			bs := &BitSet{
				length: tt.fields.length,
				data:   tt.fields.data,
			}
			bs.Flip(tt.args.offset)
			if bs.data[0] != 0x00 {
				t.Errorf("BitSet.Flip() not work")
			}
		})
	}
}

func TestBitSet_Test(t *testing.T) {
	type fields struct {
		length int64
		data   []byte
	}
	type args struct {
		offset int64
	}
	tests := []struct {
		name   string
		fields fields
		args   args
		want   bool
	}{
		{
			name: "flip bit seted",
			fields: fields{
				length: 16,
				data:   []byte{0x08, 0x00},
			},
			args: args{
				offset: 3,
			},
			want: true,
		},
		{
			name: "flip bit unseted",
			fields: fields{
				length: 16,
				data:   []byte{0x08, 0x00},
			},
			args: args{
				offset: 4,
			},
			want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			bs := &BitSet{
				length: tt.fields.length,
				data:   tt.fields.data,
			}
			if got := bs.Test(tt.args.offset); got != tt.want {
				t.Errorf("BitSet.Test() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestBitSet_Reset(t *testing.T) {
	type fields struct {
		length int64
		data   []byte
	}
	tests := []struct {
		name   string
		fields fields
	}{
		{
			name: "reset bits",
			fields: fields{
				length: 16,
				data:   []byte{0x08, 0x00},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			bs := &BitSet{
				length: tt.fields.length,
				data:   tt.fields.data,
			}
			bs.Reset()
			if bs.data[0] != 0x00 {
				t.Errorf("BitSet.Reset() not work")
			}
		})
	}
}
