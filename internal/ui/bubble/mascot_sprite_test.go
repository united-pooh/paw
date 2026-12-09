package bubble

import (
	"testing"

	"github.com/charmbracelet/x/ansi"
)

var allMascotPoses = []mascotPose{mascotPoseThinking, mascotPoseTool, mascotPosePermission, mascotPoseDone, mascotPoseError}

func TestMascotFramesAreUniform(t *testing.T) {
	for _, pose := range allMascotPoses {
		frames := mascotFrames(pose)
		if len(frames) < 2 {
			t.Fatalf("pose %d has %d frames", pose, len(frames))
		}
		for i, f := range frames {
			if len(f) != 16 {
				t.Fatalf("pose %d frame %d rows=%d", pose, i, len(f))
			}
			for y, row := range f {
				if len(row) != mascotCols {
					t.Fatalf("pose %d frame %d row %d width=%d", pose, i, y, len(row))
				}
				for _, c := range row {
					if c != '.' && mascotPalette[byte(c)] == "" {
						t.Fatalf("unknown pixel %q", c)
					}
				}
			}
		}
	}
}

func TestRenderMascotCellTransparency(t *testing.T) {
	if renderMascotCell(mascotCell{'.', '.'}, "#000000") != "" {
		t.Fatal("fully transparent cell must keep underlying text")
	}
	if got := ansi.Strip(renderMascotCell(mascotCell{'O', '.'}, "#000000")); got != "▀" {
		t.Fatalf("top-only = %q", got)
	}
	if got := ansi.Strip(renderMascotCell(mascotCell{'.', 'K'}, "#000000")); got != "▄" {
		t.Fatalf("bottom-only = %q", got)
	}
	if got := ansi.Strip(renderMascotCell(mascotCell{'O', 'W'}, "#000000")); got != "▀" {
		t.Fatalf("both = %q", got)
	}
}

func TestMascotCellsPairPixelRows(t *testing.T) {
	cells := mascotCellsFor(mascotFrames(mascotPoseThinking)[0])
	if cells[0][2] != (mascotCell{'.', 'O'}) {
		t.Fatalf("cell (0,2) = %+v, want top '.' bottom 'O'", cells[0][2])
	}
	if cells[7][3] != (mascotCell{'D', 'K'}) {
		t.Fatalf("cell (7,3) = %+v, want feet row pairing", cells[7][3])
	}
}
