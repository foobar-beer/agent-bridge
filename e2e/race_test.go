//go:build race

package e2e

import "time"

const raceEnabled = true

// onTime is longer here, because the race detector slows every process down.
const onTime = 6 * time.Second
