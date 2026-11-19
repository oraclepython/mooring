package pos

import "testing"

func TestPosString(t *testing.T) {
	if got, want := (Pos{Offset: 6, Line: 3, Col: 7}).String(), "line 3, column 7"; got != want {
		t.Errorf("String() = %q, want %q", got, want)
	}
}

func TestErrorString(t *testing.T) {
	e := &Error{Pos: Pos{Offset: 15, Line: 1, Col: 16}, Msg: "unterminated string"}
	if got, want := e.Error(), "line 1, column 16: unterminated string"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
}
