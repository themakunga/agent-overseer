package tui

import (
	"fmt"
	"testing"
)

func TestPreview(t *testing.T) {
	m := sampleModel()
	fmt.Print(m.View().Content)
	m.detail = true
	m.selected = 3
	fmt.Print("\n--- DETAIL ---\n\n")
	fmt.Print(m.View().Content)
}
