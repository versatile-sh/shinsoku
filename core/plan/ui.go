package plan

import "fmt"

// ValidateUI accepts the run views a configuration may name: empty, stream or tui.
func ValidateUI(ui string) error {
	switch ui {
	case "", "stream", "tui":
		return nil
	}
	return fmt.Errorf("ui is %q (fix: use stream or tui)", ui)
}
