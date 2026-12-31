//go:build !race

package e2e

import "time"

const raceEnabled = false

// onTime is the promise of the design for new mail.
var onTime = promised(2 * time.Second)
