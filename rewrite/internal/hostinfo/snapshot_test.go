package hostinfo

import "testing"

func BenchmarkSnapshot(b *testing.B) {
	for i := 0; i < b.N; i++ {
		if _, err := Snapshot(); err != nil {
			b.Fatal(err)
		}
	}
}
