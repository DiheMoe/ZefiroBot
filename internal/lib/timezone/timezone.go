package timezone

import "time"

const BeijingOffset = 8 * 60 * 60

// 中国没有夏令时，所以用固定的 UTC+8，不读系统时区。
var Beijing = time.FixedZone("UTC+8", BeijingOffset)
