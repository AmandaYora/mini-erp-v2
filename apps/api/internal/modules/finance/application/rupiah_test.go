package application

import "testing"

func TestRupiah(t *testing.T) {
	for v, want := range map[int64]string{
		0: "Rp 0", 999: "Rp 999", 1000: "Rp 1.000", 123456789012: "Rp 123.456.789.012", -123456: "-Rp 123.456",
	} {
		if got := rupiah(v); got != want {
			t.Errorf("rupiah(%d) = %q, want %q", v, got, want)
		}
	}
}
