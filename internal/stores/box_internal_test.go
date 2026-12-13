package stores

import (
	"testing"

	"github.com/mmcloughlin/geohash"
)

func TestCellBoxClampsAtTheAntimeridian(t *testing.T) {
	t.Parallel()
	// "zzzzz" touches lng 180 and lat 90; its eastern and northern neighbours wrap.
	b := cellBox("zzzzz")
	if b.MinLng < -180 || b.MaxLng > 180 || b.MinLat < -90 || b.MaxLat > 90 {
		t.Fatalf("box %+v leaves the valid range", b)
	}
	if cell := geohash.BoundingBox("zzzzz"); b.MaxLng != 180 || b.MinLng >= cell.MinLng {
		t.Fatalf("box %+v should run from just west of the cell to 180", b)
	}
}
