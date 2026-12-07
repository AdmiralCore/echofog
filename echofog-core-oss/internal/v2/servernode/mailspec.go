package servernode

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// MailSpec are the limits of the mail an anchor holds; a field that is not there keeps the anchor's number.
type MailSpec struct {
	// QuotaPerRecipient is what waits in one queue, that of one recipient.
	QuotaPerRecipient ByteSize `json:"quota_per_recipient,omitempty"`
	// QuotaPerSender is what is taken in a day from one node that hands mail over for its senders.
	QuotaPerSender ByteSize `json:"quota_per_sender,omitempty"`
	// MaxTotal is all the mail held: what it may take of the disk.
	MaxTotal ByteSize `json:"max_total,omitempty"`
}

// ByteSize is a number of bytes. In the file it is a number, or a text of a whole number with an optional suffix:
// K, M, G, with or without "B" or "iB", each 1024 times the one before.
type ByteSize int64

func (s *ByteSize) UnmarshalJSON(b []byte) error {
	text := string(b)
	if len(b) > 0 && b[0] == '"' {
		if err := json.Unmarshal(b, &text); err != nil {
			return err
		}
	}
	num := strings.ToUpper(strings.TrimSpace(text))
	shift := 0
	for i, unit := range []string{"K", "M", "G"} {
		for _, suffix := range []string{unit + "IB", unit + "B", unit} {
			if rest, ok := strings.CutSuffix(num, suffix); ok {
				num, shift = strings.TrimSpace(rest), 10*(i+1)
				break
			}
		}
		if shift != 0 {
			break
		}
	}
	n, err := strconv.ParseInt(num, 10, 64)
	if err != nil || n <= 0 || n > math.MaxInt64>>shift {
		return fmt.Errorf("size %q: want a positive whole number of bytes, or one with KB, MB or GB", text)
	}
	*s = ByteSize(n << shift)
	return nil
}
