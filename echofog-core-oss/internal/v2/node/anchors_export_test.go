package node

import "github.com/echofog/echofog-core/internal/v2/mailbox"

// MailboxLimits are the limits of the node's mailbox relay.
var MailboxLimits = func(r *Runtime) mailbox.Limits { return r.mailSrv.Limits() }

// ListedAnchor is what the mailbox relay asks about a forwarding relay.
var ListedAnchor = func(r *Runtime, node [32]byte) bool { return r.listedAnchor(node) }

// ClientDialOpt is the dial options of the mailbox client.
var ClientDialOpt = func(r *Runtime, device [32]byte) DialOpt { return r.clientDialOpt(device) }

// MailBatch is how the letters of one answer reach the chat.
var MailBatch = mailBatch
