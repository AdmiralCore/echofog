package call

import "time"

// fecShareHold is how long a stream's loss stays below its parity share before the share comes a step down.
const fecShareHold = 5 * time.Second
