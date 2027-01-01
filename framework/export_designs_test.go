package binnenkern

// FootLines are the lines at the bottom of a page.
func FootLines(text string, room float64) []string {
	lines, _ := footLines(text, room)
	return lines
}
