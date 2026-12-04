package model

import "regexp"

// MarkerPrefix opens the comment text that carries an entity id inside a
// block's braces.
const MarkerPrefix = "mooring-id:"

var markerRE = regexp.MustCompile(`^#\s*mooring-id:\s*(\S+)\s*$`)

// MarkerLine returns the marker comment line for id.
func MarkerLine(id string) string { return "# " + MarkerPrefix + " " + id }

// MarkerID reads an id from comment text of the form "# mooring-id: <id>".
// It does not validate the id.
func MarkerID(commentText string) (string, bool) {
	m := markerRE.FindStringSubmatch(commentText)
	if m == nil {
		return "", false
	}
	return m[1], true
}
