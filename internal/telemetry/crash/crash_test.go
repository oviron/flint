package crash

import "testing"

func TestTail(t *testing.T) {
	tail := NewTail(8)
	tail.Write([]byte("abc"))
	tail.Write([]byte("defgh"))
	if got := string(tail.Bytes()); got != "abcdefgh" {
		t.Fatal(got)
	}
	tail.Write([]byte("ij"))
	if got := string(tail.Bytes()); got != "cdefghij" {
		t.Fatal(got)
	}
	tail.Write([]byte("0123456789"))
	if got := string(tail.Bytes()); got != "23456789" {
		t.Fatal(got)
	}
}
