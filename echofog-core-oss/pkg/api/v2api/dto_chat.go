package v2api

import "github.com/echofog/echofog-core/internal/services/convlog"

// The DTOs of the chats, groups, files and calls the protocol 2 message backend answers (E19-2c). Plain data.

// AchievementDTO is one achievement of the list.
type AchievementDTO struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"` // "personal" or "shared"
	Progress int    `json:"progress"`
	Goal     int    `json:"goal"`
	Unlocked bool   `json:"unlocked"`
	// At is the signed time (ms) at which the rule became true; 0 for a count goal.
	At int64 `json:"at,omitempty"`
}

// AchievementsDTO is the list and the state of the "do not show my achievements" switch.
type AchievementsDTO struct {
	Hidden bool             `json:"hidden"`
	Items  []AchievementDTO `json:"items"`
}

// ChannelDTO is one channel of a group, a category, or (ChatMainChannel) the main channel.
type ChannelDTO struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Voice    bool   `json:"voice"`
	Topic    string `json:"topic,omitempty"`
	ReadOnly bool   `json:"readOnly"` // only managers post (an announcements channel)
	// Broadcast: a read-only channel shown as a feed of posts (readers react and comment, nothing else)
	Broadcast bool   `json:"broadcast,omitempty"`
	Position  int32  `json:"position"`
	Parent    string `json:"parent,omitempty"`   // the category it is in
	Category  bool   `json:"category,omitempty"` // a category: a heading for the channels in it
	SlowSecs  uint32 `json:"slowSecs,omitempty"` // slow mode: seconds between a member's messages
	Open      string `json:"open,omitempty"`     // the main channel: the channel the group opens on
	// Overrides are what roles may do in it otherwise than in the group (role "*": everyone)
	Overrides []convlog.Override `json:"overrides,omitempty"`
	Unread    int                `json:"unread"`
	LastTS    int64              `json:"lastTs"` // ms
	// Mentions: unread messages that name me; Last: the channel's last message (the column shows it)
	Mentions int          `json:"mentions,omitempty"`
	Last     *ChatMessage `json:"last,omitempty"`
	// CanSend: I may post in it; CanJoin: I may join its call (a voice room)
	CanSend bool `json:"canSend"`
	CanJoin bool `json:"canJoin"`
	// Call: a voice room's call going on now, with who is in it
	Call *GroupCall `json:"call,omitempty"`
}

// ChannelSpec is a channel or a category as the app wants it (ChatChannelSave), or the main
// channel's settings (ChatMainChannelSave: ID, Voice, Category and Parent are not used).
type ChannelSpec struct {
	ID       string `json:"id"` // "" creates a new channel
	Name     string `json:"name"`
	Voice    bool   `json:"voice"`
	Topic    string `json:"topic"`
	ReadOnly bool   `json:"readOnly"`
	// Broadcast makes it a broadcast channel (read-only as well)
	Broadcast bool   `json:"broadcast"`
	Position  int32  `json:"position"`
	Parent    string `json:"parent"`
	Category  bool   `json:"category"`
	SlowSecs  uint32 `json:"slowSecs"`
	Open      string `json:"open"`
	// Overrides: per role, the channel's permissions granted (allow) or taken (deny) in it
	Overrides []convlog.Override `json:"overrides"`
}

// ChatAttachments is what ChatAttachments returns.
type ChatAttachments struct {
	Media []ChatMessage `json:"media"` // photos and videos
	Files []ChatMessage `json:"files"` // every other file
	Links []ChatLink    `json:"links"`
}

// ChatLink is a link a message carries.
type ChatLink struct {
	URL       string `json:"url"`
	MessageID string `json:"messageId"`
	Author    string `json:"author"`
	Mine      bool   `json:"mine"`
	TS        int64  `json:"ts"` // ms
}

// ChatMessage is a message as a chat shows it: every operation on it resolved (the text after
// edits, deleted, reactions, pin, replies in its thread) and, for my own, its delivery state.
type ChatMessage = convlog.Message

// ChatReaction is one emoji on a message and who set it.
type ChatReaction = convlog.Reaction

// ChatPage is one page of a chat or a thread; Next is the cursor of the following page, "" at the
// end.
type ChatPage struct {
	Messages []ChatMessage `json:"messages"`
	Next     string        `json:"next"`
}

// ChatSearchHit is a message that holds the words searched for: the chat it is in, the message,
// a piece of its text and the character ranges of Snippet to highlight (CHAT-SEARCH-1).
type ChatSearchHit struct {
	Ref     ChatRef     `json:"ref"`
	Message ChatMessage `json:"message"`
	Snippet string      `json:"snippet"`
	Marks   [][2]int    `json:"marks"`
}

// ChatSearchPage is a page of hits, the newest first; Next resumes the search, "" at the end.
type ChatSearchPage struct {
	Hits []ChatSearchHit `json:"hits"`
	Next string          `json:"next"`
}

// ChatRef names a chat: a direct chat with a peer (Kind "dm", ID its peer id hex) or a group (Kind
// "group", ID the group id).
type ChatRef struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	// Channel is a group's channel ("" the main one); history, sending and reading follow it.
	Channel string `json:"channel,omitempty"`
}

// ConvCan is what I may do in a chat.
type ConvCan struct {
	Send     bool `json:"send"`     // write messages
	Files    bool `json:"files"`    // send files
	Links    bool `json:"links"`    // post links
	Threads  bool `json:"threads"`  // write in threads
	React    bool `json:"react"`    // react to messages
	Pin      bool `json:"pin"`      // pin for everyone
	Manage   bool `json:"manage"`   // change the group: members' roles, its settings
	Channels bool `json:"channels"` // create, change and order channels and categories
	Roles    bool `json:"roles"`    // give roles and define them
	Invite   bool `json:"invite"`   // hand out the group's invitation
	Call     bool `json:"call"`     // start or join a call
	Stream   bool `json:"stream"`   // share a screen or a camera
	// SlowFree: slow mode does not hold me back (who may moderate or manage channels)
	SlowFree bool `json:"slowFree,omitempty"`
	// Info: change the group's name and description (manage group).
	Info bool `json:"info,omitempty"`
	// MentionAll: write "@all".
	MentionAll bool `json:"mentionAll,omitempty"`
	// MutedUntil: I am in a timeout until then (unix seconds; 0 none)
	MutedUntil int64 `json:"mutedUntil,omitempty"`
}

// ConvChange is pushed to the app when a chat changes: the chat-list entry and the messages that
// are new or changed.
type ConvChange struct {
	Ref          ChatRef         `json:"ref"`
	Conversation ConversationDTO `json:"conversation"`
	Messages     []ChatMessage   `json:"messages"`
	// Reload: the whole chat was computed again (a membership change); read it afresh.
	Reload bool `json:"reload,omitempty"`
	// Rev grows with every change; one older than the last one seen for a chat is stale.
	Rev uint64 `json:"rev"`
	// Prefs: another device changed the silence or the rule of this chat; read them again.
	Prefs bool `json:"prefs,omitempty"`
}

// ConversationDTO is one entry of the chat list.
type ConversationDTO struct {
	Ref    ChatRef      `json:"ref"`
	Conv   string       `json:"conv"`
	Title  string       `json:"title,omitempty"` // a group's title (a direct chat is named by the contact)
	Last   *ChatMessage `json:"last,omitempty"`
	LastTS int64        `json:"lastTs"` // ms
	Unread int          `json:"unread"`
	// MutedUntil: notifications of this chat are silenced until then (unix seconds; 0 none)
	MutedUntil int64 `json:"mutedUntil,omitempty"`
	Request    bool  `json:"request"` // a stranger's chat: shown among the message requests
	// Asks: a message request waits for a decision (protocol 2; a former contact's chat is a stranger's and asks nothing)
	Asks bool `json:"asks,omitempty"`
	// ByLink: the request came by the public link
	ByLink bool `json:"byLink,omitempty"`
	// HidesPresence: the contact asks not to be shown as online or last seen
	HidesPresence bool `json:"hidesPresence,omitempty"`
	// Upgraded: the chat runs on the log, so replies, threads, edits, deletes, reactions and pins
	// work. A group runs on it once every member's app does; until then only plain messages.
	Upgraded bool `json:"upgraded"`
	// Restoring: the chat's record was damaged and it is still being computed again.
	Restoring bool `json:"restoring,omitempty"`

	// Kind is "direct", "group" or "channel"; Name is what the list shows (the contact's alias,
	// the group's title).
	Kind string `json:"kind"`
	Name string `json:"name"`
	// Description: a group's description (protocol 2).
	Description string `json:"description,omitempty"`
	// a direct chat: the other side, whether it is connected, whether I blocked it
	PeerID string `json:"peerId,omitempty"`
	PubKey string `json:"pubKey,omitempty"`
	Avatar string `json:"avatar,omitempty"` // the picture I set for the contact (base64)
	Online bool   `json:"online"`
	// LastSeen is when a mutual contact was last heard from, unix ms; zero when not known.
	LastSeen int64 `json:"lastSeen,omitempty"`
	Blocked  bool  `json:"blocked"`
	// a group: my role and how many are in it
	Role    string `json:"role,omitempty"`
	Members int    `json:"members,omitempty"`
	// Can is what I may do in the chat.
	Can ConvCan `json:"can"`
	// a group I joined and wait to be let in: "approval", "admission" or "noroute" (group_pending.go),
	// "nobody" when no member who may let me in is there (protocol 2)
	Pending string `json:"pending,omitempty"`
	// PendingUntil: for a group we wait to be let into, the time (unix seconds) up to which the request
	// is repeated (protocol 2)
	PendingUntil int64 `json:"pendingUntil,omitempty"`
	// PendingExpired: that time has passed and nobody answered; the request is not repeated
	PendingExpired bool `json:"pendingExpired,omitempty"`
	// Ended: a space we were removed from ("removed") or banned from ("banned") and its line stays in the list (1d stub).
	Ended string `json:"ended,omitempty"`
	// a group whose requests to join wait for me to decide (those who let members in)
	Requests int `json:"requests,omitempty"`
	// Closed: the owner deleted the space; it is an archive to read, and the window takes it off the list
	Closed bool `json:"closed,omitempty"`
}

// DanmakuDTO is a running comment a screen shows.
type DanmakuDTO struct {
	Text string `json:"text"`
	Tone string `json:"tone,omitempty"`
}

// DiceDTO is what a screen draws of a fair roll of dice or a coin (MSG-DICE-1, docs/protocol/v2/dice.md section 14).
// It carries no secret and no commitment. "Verified" is a property of this node: every check of dice.md section 8
// held here.
type DiceDTO struct {
	Roll     string   `json:"roll"`
	Opener   string   `json:"opener"`
	Sides    int      `json:"sides"`
	Phase    string   `json:"phase"` // open, close, result, void, uncheckable, info
	Parts    []string `json:"parts,omitempty"`
	Value    int      `json:"value,omitempty"`
	Verified bool     `json:"verified,omitempty"`
	Reroll   int      `json:"reroll,omitempty"`
	Reason   string   `json:"reason,omitempty"`
	AtFault  []string `json:"atFault,omitempty"`
}

// GroupCall is a call that a member started in a group.
type GroupCall struct {
	Room string `json:"room,omitempty"` // the voice room ("" the group's own call)
	// Members are who is in the call: those who announced it lately (everybody in a call repeats
	// the announcement every callAliveEvery) and have not said they left.
	Members     []string `json:"members,omitempty"`
	CallID      string   `json:"callId"`
	Coordinator string   `json:"coordinator"`
	From        string   `json:"from"`
	StartedAt   int64    `json:"startedAt"`
	LastSeen    int64    `json:"lastSeen"` // when somebody in the call last said it is still going
}

type GroupDTO struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Kind        string `json:"kind"`
	ReadOnly    bool   `json:"readOnly"`
	Creator     string `json:"creator"`
	CreatedAt   int64  `json:"createdAt"`
	Members     int    `json:"members"`
	MyRole      string `json:"myRole"`
	// Closed: the owner closed the group; it is an archive to read
	Closed bool `json:"closed,omitempty"`
	// PendingUntil: while we wait to be let in, the time (unix seconds) up to which the request is
	// repeated (protocol 2)
	PendingUntil int64 `json:"pendingUntil,omitempty"`
	// PendingExpired: that time has passed and nobody answered; the request is not repeated
	PendingExpired bool `json:"pendingExpired,omitempty"`
	// Ended: this node was removed from the group ("removed") or banned from it ("banned"); the line stays
	// until it is removed from the list (ForgetGroup).
	Ended string `json:"ended,omitempty"`
}

// GroupEvent tells the application that something changed in a group.
type GroupEvent struct {
	Kind        string `json:"kind"` // message members call callactive callend callthrow callcfg added removed look
	GroupID     string `json:"groupId"`
	Title       string `json:"title,omitempty"`
	From        string `json:"from,omitempty"`
	MessageID   string `json:"messageId,omitempty"`
	CallID      string `json:"callId,omitempty"`
	Coordinator string `json:"coordinator,omitempty"`
	Reason      string `json:"reason,omitempty"` // removed: "deleted" when the owner deleted the group
	Room        string `json:"room,omitempty"`   // a call: the voice room it is in ("" the group's own call)
	// a throw at the speaker in a room: the projectile and the peer ID of the avatar it flies at;
	// callcfg says whether the room allows throws (nil: not a setting event).
	Throw  string `json:"throw,omitempty"`
	Target string `json:"target,omitempty"`
	Throws *bool  `json:"throws,omitempty"`
	// callcfg: the room's switches the message named (name -> on); Throws is the throw switch of them
	Switches map[string]bool `json:"switches,omitempty"`
	// calldoor: knock and cancel reach an opener; waiting, admitted and closed reach the knocker
	Phase string `json:"phase,omitempty"`
	// callscrawl and calldanmaku: what the screen draws over the stream
	Scrawl  *ScrawlDTO  `json:"scrawl,omitempty"`
	Danmaku *DanmakuDTO `json:"danmaku,omitempty"`
	// callclip: somebody in the call cut a clip of this stream, this many seconds long
	ClipStream  string `json:"clipStream,omitempty"`
	ClipSeconds int    `json:"clipSeconds,omitempty"`
	// callsnap: somebody in the call took a snapshot of this many tiles (MSG-BOOTH-1)
	SnapTiles int `json:"snapTiles,omitempty"`
	// callother: how many are in the other room of the voice channel
	Count int `json:"count,omitempty"`
	// calldice: a roll of fair dice or a coin among the people of the call
	Dice *DiceDTO `json:"dice,omitempty"`
	// callstage: the mode, the epoch and the speakers (call peers, hex); callhand: From raised (Up) or lowered a hand
	Mode     string   `json:"mode,omitempty"`
	Epoch    uint32   `json:"epoch,omitempty"`
	Speakers []string `json:"speakers,omitempty"`
	Up       bool     `json:"up,omitempty"`
}

// GroupFileDTO is the file of a group message; its transfer (GetFileTransfer with ID) has the state.
type GroupFileDTO struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Size int64  `json:"size"`
	Mime string `json:"mime,omitempty"`
	// a picture's thumbnail (base64 JPEG) and its size
	Thumb string `json:"thumb,omitempty"`
	TW    int    `json:"tw,omitempty"`
	TH    int    `json:"th,omitempty"`
	// Channel and Thread are where in a space it was posted ("" the main channel, no thread)
	Channel string `json:"channel,omitempty"`
	Thread  string `json:"thread,omitempty"`
}

// GroupInviteDTO is one invitation of a group.
type GroupInviteDTO struct {
	N     string `json:"n"`
	Label string `json:"label,omitempty"`
	Exp   int64  `json:"exp"`            // unix seconds
	Uses  uint32 `json:"uses,omitempty"` // 0: no limit
	Used  uint32 `json:"used"`
	Role  string `json:"role,omitempty"`
	// Approval: who comes with it waits until someone who lets members in accepts them
	Approval bool   `json:"approval,omitempty"`
	Issuer   string `json:"issuer"`
	Mine     bool   `json:"mine"`
	State    string `json:"state"`             // active, used, expired, revoked
	Link     string `json:"link,omitempty"`    // ours only: its maker keeps it
	WebLink  string `json:"webLink,omitempty"` // its https form
	// CanRevoke: its maker, or who manages roles
	CanRevoke bool `json:"canRevoke"`
}

// GroupInvitePreview is what a group invitation says about its group, read from the invitation
// alone: nothing is fetched and nothing joined. A chat shows it on a card for an invitation
// someone posted; joining stays a separate, deliberate step.
type GroupInvitePreview struct {
	GroupID string `json:"groupId"`
	Title   string `json:"title"`
	Kind    string `json:"kind"`    // group, channel or room
	Members int    `json:"members"` // the members the invitation names (who can let one in)
	// Approval: who comes with it waits until someone who lets members in accepts them
	Approval bool  `json:"approval,omitempty"`
	Exp      int64 `json:"exp,omitempty"` // until when it lets people in, unix seconds; 0 no term
	Expired  bool  `json:"expired,omitempty"`
	Joined   bool  `json:"joined,omitempty"` // I am in the group already
}

// GroupInviteSpec is an invitation as the app wants it made.
type GroupInviteSpec struct {
	Label string `json:"label"`
	Hours int    `json:"hours"` // how long it lets people in: 1 hour to 31 days
	Uses  uint32 `json:"uses"`  // 0: no limit
	Role  string `json:"role"`  // "": the group's default role
	// Approval: who comes with it waits until someone who lets members in accepts them
	Approval bool `json:"approval"`
}

// GroupJoinRequestDTO is a request waiting for a decision.
type GroupJoinRequestDTO struct {
	PeerID string `json:"peerId"`
	TS     int64  `json:"ts"`
	Invite string `json:"invite,omitempty"` // the invitation's note
	// Name and Avatar: the newcomer's profile in a space both are in; the avatar is a data URL
	Name   string `json:"name,omitempty"`
	Avatar string `json:"avatar,omitempty"`
}

// GroupLookDTO is the look a group has (protocol 2, docs/protocol/v2/group-look.md): the preset the screen parses
// and checks, the file of the group that holds its picture or video, who published it and when (ms). An empty
// Preset: the group has no look.
type GroupLookDTO struct {
	Preset string `json:"preset"`
	Fid    string `json:"fid,omitempty"`
	By     string `json:"by,omitempty"`
	At     int64  `json:"at,omitempty"`
}

type GroupMemberDTO struct {
	PeerID    string `json:"peerId"`
	Role      string `json:"role"`
	RoleTitle string `json:"roleTitle,omitempty"` // a custom (or renamed) role's name
	RoleColor uint32 `json:"roleColor,omitempty"` // 0xRRGGBB
	JoinedAt  int64  `json:"joinedAt"`
	IsMe      bool   `json:"isMe"`
	Online    bool   `json:"online"` // the node has a link to them now (oneself: always)
	// Name and Avatar: the member's own profile in this space (member-profile.md); the avatar is a data URL
	Name   string `json:"name,omitempty"`
	Avatar string `json:"avatar,omitempty"`
	// HidesPresence: a contact that asks not to be shown as online or last seen
	HidesPresence bool `json:"hidesPresence,omitempty"`
	// CanAddContact: the member allowed the others of the space to add them as a contact (AddContactFromSpace)
	CanAddContact bool `json:"canAddContact,omitempty"`
	// what I may do to this member: remove, ban, give one of Roles (its present role included),
	// hand the group over to them
	CanKick     bool     `json:"canKick"`
	CanBan      bool     `json:"canBan"`
	Roles       []string `json:"roles,omitempty"`
	CanTransfer bool     `json:"canTransfer"`
	// Forked: the owner was seen signing two events after one (protocol 2)
	Forked bool `json:"forked,omitempty"`
	// Timeout: until when they may not write (unix seconds, 0 none); CanTimeout: I may give or
	// lift one (a member below my rank, and I may remove members)
	Timeout    int64 `json:"timeout,omitempty"`
	CanTimeout bool  `json:"canTimeout"`
}

type GroupMessageDTO struct {
	ID        string        `json:"id"`
	GroupID   string        `json:"groupId"`
	Sender    string        `json:"sender"`
	Text      string        `json:"text"`
	Timestamp int64         `json:"timestamp"`
	IsMine    bool          `json:"isMine"`
	Delivered int           `json:"delivered"` // members whose node took it at once
	Queued    int           `json:"queued"`    // members who are offline: it is sent when they are back
	Failed    int           `json:"failed"`
	File      *GroupFileDTO `json:"file,omitempty"` // a file posted in the group (Text is its name)
	// Verified: the author is certain, by their signature or because the message came over their
	// own session. Only history from a member of an older version can be unverified.
	Verified bool `json:"verified"`
}

// GroupModEntry is one line of a group's moderation log.
type GroupModEntry = convlog.ModEntry

// GroupRoleDTO is one role of a group.
type GroupRoleDTO struct {
	ID      string `json:"id"`    // "" in GroupRoleSave: a new role
	Title   string `json:"title"` // what the app shows ("" the built-in name)
	Color   uint32 `json:"color"` // 0xRRGGBB, 0 none
	Rank    int    `json:"rank"`  // members act only on lower ranks; the owner is 100
	Perms   uint32 `json:"perms"` // permission bits (convlog.Perm*)
	Builtin bool   `json:"builtin"`
	Members int    `json:"members"`
	// what I may do with it: change it (and give it), remove it
	CanEdit   bool `json:"canEdit"`
	CanRemove bool `json:"canRemove"`
}

// GroupSnapshotInfo is what an import brought.
type GroupSnapshotInfo struct {
	Group  GroupDTO `json:"group"`
	Events int      `json:"events"` // new to this log
}

// AccountImportInfo is what a copy of the account brought back (ACCOUNT-EXPORT-1): the spaces are joined in the background.
type AccountImportInfo struct {
	Contacts int  `json:"contacts"`
	Rules    int  `json:"rules"`
	Profile  bool `json:"profile"`
	Spaces   int  `json:"spaces"` // being joined
}

// IncomingCall is a call invitation of a direct chat (T11.4b): the event the desktop shows as
// "call:incoming", or as "call:missed" when the invitation came too late to ring.
type IncomingCall struct {
	CallID      string `json:"callId"`
	Coordinator string `json:"coordinator"`
	From        string `json:"from"`      // the node ID of the caller
	Timestamp   int64  `json:"timestamp"` // when the invitation was written, ms
	Missed      bool   `json:"missed"`
	// Elsewhere: another device of the account answered or refused this call, stop ringing.
	Elsewhere bool `json:"elsewhere,omitempty"`
}

// MessageStateDTO: a message of ours was handed on ("sent"), confirmed by the recipient
// ("delivered") or given up ("expired"). Protocol 2 tells "offline", "relayed", "delivered", "read" and
// "expired".
type MessageStateDTO struct {
	PeerID string `json:"peer_id"`
	ID     string `json:"id"`
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"` // why it is "stale" or "expired"
}

// ScrawlDTO is a scrawl segment a screen draws; the colour is the sender's, chosen by the receiving node.
type ScrawlDTO struct {
	Color  int              `json:"color"`
	Width  int              `json:"width"`
	Points []ScrawlPointDTO `json:"points"`
}

// ScrawlPointDTO is one point of a scrawl segment: milliseconds from its start and a place in the video
// frame (0..4095 on both axes).
type ScrawlPointDTO struct {
	T int `json:"t"`
	X int `json:"x"`
	Y int `json:"y"`
}

// SendRequest is a message to send.
type SendRequest struct {
	Text    string `json:"text"`
	ReplyTo string `json:"replyTo,omitempty"` // the message answered
	Thread  string `json:"thread,omitempty"`  // the root message of the thread (a comment)
	// Metadata is the optional JSON block the sender attaches to the message: a drawing
	// (docs/protocol/v2/doodles.md), a tone, and so on. It never changes how an older client shows
	// the message: the text stays the fallback.
	Metadata string `json:"metadata,omitempty"`
	// Mentions are the node IDs the message names; MentionAll names everybody (needs the right).
	Mentions   []string `json:"mentions,omitempty"`
	MentionAll bool     `json:"mentionAll,omitempty"`
}

// VoiceRequest is a recording to send as a voice message (E29-VOICE-1).
type VoiceRequest struct {
	Audio   string `json:"audio"`            // base64: the WebM (Opus) file the window recorded
	Levels  string `json:"levels,omitempty"` // base64: the loudness of every 20 ms, 0..255, for the waveform
	ReplyTo string `json:"replyTo,omitempty"`
	Thread  string `json:"thread,omitempty"`
}

// VoiceClipDTO is the clip of a voice message: the audio, or word that it is still on its way or failed to come.
type VoiceClipDTO struct {
	Audio    string `json:"audio,omitempty"` // base64: Ogg Opus
	Fetching bool   `json:"fetching,omitempty"`
	Failed   bool   `json:"failed,omitempty"`
}

// VoiceMemberDTO is one member present in a voice room.
type VoiceMemberDTO struct {
	PeerID string `json:"peerId"`
	Muted  bool   `json:"muted"`
	Camera bool   `json:"camera,omitempty"`
	Stream bool   `json:"stream,omitempty"`
}
