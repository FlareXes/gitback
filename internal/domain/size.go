package domain

import "fmt"

// FormatBytes writes a size the way a person reads it: "512 B", "33.7 MB".
// Units are powers of 1024.
func FormatBytes(b int64) string {

	units := []string{"B", "KB", "MB", "GB", "TB", "PB", "EB"}

	size := float64(b)
	unit := 0

	for size >= 1024 && unit < len(units)-1 {
		size /= 1024
		unit++
	}

	// Whole bytes need no decimal places.
	if unit == 0 {
		return fmt.Sprintf("%d %s", b, units[unit])
	}

	return fmt.Sprintf("%.1f %s", size, units[unit])
}
