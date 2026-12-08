package chatpb

// Limits of the delivery parts of chat/2 (services.md 4).
const (
	// MaxIntro bounds a serialised Intro.
	MaxIntro = 16384
	// MaxIntroBucket is the largest plaintext bucket of a message that carries an intro.
	MaxIntroBucket = 16384
	// MaxIntroAnchors bounds the anchors/1 envelope of an intro.
	MaxIntroAnchors = 640
	// MeetSecretLen is the length of the meeting secret of an account.
	MeetSecretLen = 16
	// CardHashLen is the length of the card version hash in a personal message.
	CardHashLen = 8
	// MaxProfileName is counted in characters, as the name of a member of a space.
	MaxProfileName = 64
	// MaxAvatar bounds the avatar of a profile.
	MaxAvatar = 16 << 10
	// MaxCallID bounds the id of a call.
	MaxCallID = 128
	// MaxMailboxQueues bounds one announcement of queues.
	MaxMailboxQueues = 8
	// AddressNonceLen is the length of the nonce of an address request.
	AddressNonceLen = 8
	// QueueIDLen is the length of a mailbox queue ID.
	QueueIDLen = 16
)
