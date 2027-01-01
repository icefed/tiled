package tiled

import (
	"bytes"
	"os"
	"testing"

	"github.com/icefed/tiled/pkg/bitset"
)

func TestStateWriter_Write(t *testing.T) {
	// Prepare temporary file
	tmpfile, err := os.OpenFile(t.TempDir()+"testwriter", os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(tmpfile.Name())
	defer tmpfile.Close()

	// Test cases
	testCases := []struct {
		name           string
		pieceSize      int64
		writeData      []byte
		expectedBitSet []int64
		expectedOffset int64
	}{
		{
			name:           "Single piece write",
			pieceSize:      100,
			writeData:      bytes.Repeat([]byte{1}, 100),
			expectedBitSet: []int64{0},
			expectedOffset: 100,
		},
		{
			name:           "Multi-piece write",
			pieceSize:      100,
			writeData:      bytes.Repeat([]byte{1}, 250),
			expectedBitSet: []int64{0, 1},
			expectedOffset: 250,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			// Reset file
			if err := tmpfile.Truncate(0); err != nil {
				t.Fatal(err)
			}
			if _, err := tmpfile.Seek(0, 0); err != nil {
				t.Fatal(err)
			}

			// Create state writer
			state := bitset.New(10)
			sw := &stateWriter{
				piecesize: tc.pieceSize,
				state:     state,
				file:      tmpfile,
				offset:    0,
			}

			// Perform write
			n, err := sw.Write(tc.writeData)
			if err != nil {
				t.Fatalf("Unexpected error: %v", err)
			}

			// Verify write length
			if n != len(tc.writeData) {
				t.Errorf("Expected write length %d, got %d", len(tc.writeData), n)
			}

			// Verify offset
			if sw.offset != tc.expectedOffset {
				t.Errorf("Expected offset %d, got %d", tc.expectedOffset, sw.offset)
			}

			// Verify bitset
			for _, bit := range tc.expectedBitSet {
				if !sw.state.Test(bit) {
					t.Errorf("Expected bit %d to be set", bit)
				}
			}
		})
	}
}

func TestStateWriter_WriteAt(t *testing.T) {
	// Prepare temporary file
	tmpfile, err := os.OpenFile(t.TempDir()+"testwriteat", os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(tmpfile.Name())
	defer tmpfile.Close()

	// Test cases
	testCases := []struct {
		name           string
		pieceSize      int64
		writeOffset    int64
		writeData      []byte
		expectedBitSet []int64
		expectedError  bool
	}{
		{
			name:           "Valid piece-aligned write",
			pieceSize:      100,
			writeOffset:    200,
			writeData:      bytes.Repeat([]byte{1}, 100),
			expectedBitSet: []int64{2},
			expectedError:  false,
		},
		{
			name:          "Invalid non-aligned write",
			pieceSize:     100,
			writeOffset:   150,
			writeData:     bytes.Repeat([]byte{1}, 100),
			expectedError: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			// Reset file
			if err := tmpfile.Truncate(0); err != nil {
				t.Fatal(err)
			}

			// Create state writer
			state := bitset.New(10)
			sw := &stateWriter{
				piecesize: tc.pieceSize,
				state:     state,
				file:      tmpfile,
			}

			// Perform WriteAt
			n, err := sw.WriteAt(tc.writeData, tc.writeOffset)

			// Verify error condition
			if tc.expectedError {
				if err == nil {
					t.Error("Expected error, got nil")
				}
				return
			}

			// Verify no error for valid case
			if err != nil {
				t.Fatalf("Unexpected error: %v", err)
			}

			// Verify write length
			expectedLength := len(tc.writeData)
			if n != expectedLength {
				t.Errorf("Expected write length %d, got %d", expectedLength, n)
			}

			// Verify bitset
			for _, bit := range tc.expectedBitSet {
				if !sw.state.Test(bit) {
					t.Errorf("Expected bit %d to be set", bit)
				}
			}
		})
	}
}
