package services

import "time"

// timeNow is the clock for values the application stamps itself (UTC). Expiry and rate windows use
// the database clock instead, so every instance agrees.
var timeNow = func() time.Time { return time.Now().UTC() }
