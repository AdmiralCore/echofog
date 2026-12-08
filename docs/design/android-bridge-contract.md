# Android bridge contract: the names the frontend calls

Appendix to [android-client.md](android-client.md) §2. Snapshot of 2026-11-30 (branch `pilot3-cand9`, 39ed7ff5).
A name is a method of the desktop `App` that `frontend/src` (without `dev/` and tests) references: as `App.X`,
`app().X`, `app.X`, by its name in a string, or by a named import from `@wailsjs/go/main/App` (`call.store.js`,
`peers.store.js`: these bypass `lib/api.js`, so the Android transport must replace that module too).
`Name→Other`: `App.Name` calls `NodeApi.Other`. Made by a one-off static pass, so treat a line as a lead:
group A means a protocol 2 backend declares the method, not that every input of it works, and group B or C
was read from the code of the method and its helpers only. **A listed name has the signature of `App.X`, which
is not always the signature of the backend method**: check both when a name is listed.
The headings inside a group are the file that holds the code.

| Group | Names |
|---|---|
| A | 115 |
| B | 75 |
| C | 38 |
| D | 21 |
| E | 49 |
| all | 298 |

## Open on Android

The allow list of the binding (`mobile`, E19-2d). Arguments and results are those of the desktop's `App`
(`v2api` shapes). A name that is not here answers "not available on Android yet". `*`: the host asks the user
in its own dialog first.

- Login: `GetProfiles`, `SelectProfile`, `IsRegistered`, `AutoUnlock`, `StartNode`, `GetMyID`, `GetMyPubKey`,
  `GetProtocol`. The host makes and seals the account, so there is one profile, it opens without a password,
  and `Register`, `Recover`, `Login`, `Lock` and `Logout` are not listed.
- Network: `GetNetworkStatus`, `GetAccessStatus`, `ParseInvite`, `JoinInvite`*.
- Contacts: `GetContacts`, `GetContactLink`, `AddContactByKey`*, `DeleteContact`, `SetContactProfile`,
  `BlockPeer`, `UnblockPeer`, `GetBlockedPeers`, `AcceptMessageRequest`*, `DismissMessageRequest`,
  `DismissAllMessageRequests`, `GetPrivacy`, `SetPrivacy` (who may write is kept in the phone's sealed store
  and applied to what comes in; the choice about calls is kept for the page).
- Direct chats: `ChatList`, `ChatHistory`, `ChatMessage`, `ChatSend`, `ChatMarkRead`, `ChatNotify`,
  `SetChatNotify`, `ChatMutedUntil`, `SetChatMutedUntil` (per chat: all, mentions only, none; mute until a time), `NoticeShowText`, `SetNoticeShowText` (names and text in notifications, off unless
  chosen), `ChatEdit`,
  `ChatDelete`, `ChatReact`, `ChatPin`, `ChatPins`, `GetReadReceipts`, `SetReadReceipts`, `ChatForward` (text
  and metadata: a phone holds no files), `ChatDraftPut`, `ChatDrafts`. There is no search name: the window
  searches the history it has loaded.
- Settings, storage, log and report (PHONE-SETTINGS-1): `GetSettings`, `SetSettings` (the socket knobs of a computer: read gives plain values, a save is refused in words), `GetStorageUsage`, `ClearMediaCache`, `SetAutoDownload`, `SetMediaLimit`, `ConnectionReport` (the anonymous report of the app layer), `GetLogs`, `GetLogsText` (the node's own log ring, scrubbed of addresses and ids), `LogUI`. `ExportLogs` and `SaveConnectionReport` are the host's: the core makes a file of its own text (the host-only command `export_path`, kind `logs` or `report`, under `export/`, the newest four kept), the user chooses in the host's dialog between a place for it and the system's sharing (ACTION_SEND with the end of the text), and the page is told the file's name. Whatever text the page sends with the call is not read. `BuildDevReport` and `ShowDevReport` are a computer's (a zip on the desktop); the window does not offer them on a phone.
- Way into the network: `GetCountry`, `SetCountry`*, `GetBootstrapNodes`, `AddBootstrapNode`*,
  `RemoveBootstrapNode`*, `CheckBootstrapNode`, `RevokeContactLink`*, `ForgetRemembered` (a node ID, or
  "" for all remembered nodes: it only takes a fallback away, as forgetting a space takes only the copy).
- Spaces: `ListGroups`, `CreateGroup`, `InspectGroupInvite`, `JoinGroup`*, `RetryPendingJoins`, `LeaveGroup`*,
  `ForgetGroup`, `ListGroupMembers`, `AddGroupMember`, `SetGroupRole`, `TransferGroupOwnership`*,
  `RemoveGroupMember`*, `UnbanGroupMember`, `GroupBans`, `GroupTimeout`, `GroupRoles`, `GroupRoleSave`,
  `GroupRoleRemove`, `GroupModerationLog`, `GroupInvites`, `GroupInviteCreate`, `GroupInviteRevoke`,
  `GroupInviteContacts`, `GetGroupInvite`, `GroupJoinRequests`, `GroupJoinDecide`, `SaveSpaceMeta`,
  `GroupLook`, `SetGroupLook`, `GetGroupLookFile`.
- Channels and threads: `ChatChannels`, `ChatChannelSave`, `ChatChannelRemove`, `ChatChannelMove`,
  `ChatChannelPlace`, `ChatCategoriesSetup`, `ChatMainChannel`, `ChatMainChannelSave`, `ChatGroupPhoto`,
  `ChatThreads`, `ChatThread`, `ChatThreadTitle`, `ChatFollow`, `ChatFollowing`, `ChatAttachments`.
  Not listed: `DeleteGroup` (it takes the app password), files and paths, calls of groups and voice rooms.
- Calls of two: `InviteToCall`, `DeclineCall` (the host's "decline" buttons), `JoinRoom` (also how an invitation is accepted), `SubmitCallAnswer`, `LeaveRoom`,
  `GetCallSlots`, `GetCallRoster`, `RequestCallKeyframe`, `RestartCallBridge`, `RebuildCallBridge`. The phone is
  a leaf of a call tree. No call starts without the user's yes on a button of the host: `InviteToCall` is held until
  the host's dialog is answered; the page's microphone and `JoinRoom` are covered by that yes, by "accept" of an
  incoming call, or are asked about in a dialog of their own. A yes counts for one call (the one it was said about)
  and for a minute. The host reads the arguments of the two itself and refuses what is not exactly the plain strings
  the adapter writes (two for `JoinRoom`, one for `InviteToCall`; no escapes), so that a yes is never spent on a call
  the host could not name. The host then holds `JoinRoom` until the phone is ready: the microphone permission (asked at the
  call) and the service of the call; it ends both with `LeaveRoom`, with the page, with the call in the core, with
  "end" in its notification, or when the media link stays down for a minute. The page gets the microphone only, never
  the camera yet.
- The phone rings by itself (a notification with "accept" and "decline" and the host's own screen), while the user
  stays connected or the window is in front; the page does not ring there. Host requests: `call.accepted` takes the
  accepted ring once (`callId`, `coordinator`, `from`, `name`, or `null`); `call.route`, `call.speaker` and
  `call.earpiece` answer `route` (`bluetooth`, `wired`, `earpiece`, `speaker`, or empty outside a call), the last two
  after moving the sound. There is no request that accepts or starts a call. Events of the host: `call:accept` (ask
  for `call.accepted`) and `call:hangup` (the user ended the call outside the page: leave it).
- Voice messages: `ChatSendVoice`, `ChatVoiceClip`, `SetVoiceAutoDownload`. The page records with the web view's
  microphone, but the microphone has its own path in the host, apart from the calls' gate: the page first asks
  `voice.arm`, and the host answers `{ok}` only while a finger is on the window or left it less than two seconds ago
  (the page cannot make a touch), asks the system for the microphone at that moment if the app has none, and shows
  its own bar over the page while the recording is armed. The web view's question about the microphone is then
  answered once, to the app's own page, for the microphone alone; a question that comes with nothing armed is the
  calls'. `voice.done` ends the recording. When the app leaves the front the page gets the event `voice:stop` and
  drops the recording unsent; a page that does not end it within a second and a half is loaded anew. An armed press
  nobody uses ends in ten seconds, a recording in five and a half minutes. Errors of `voice.arm`: `gesture`,
  `denied`, `busy`.
- Own profile: `SetOwnProfile`, `AllowContactFromSpaces`, `SetAllowContactFromSpaces`* (turning it on),
  `AddContactFromSpace`*. The picture comes through the host request `avatar.pick`: the host opens the
  system's picker and answers `{data}` (base64 of a PNG, JPEG or WebP of at most 8 MB), `{cancelled}` or
  `{error: badType|tooBig|unreadable}`. No address, path or name of the file reaches the page.
- User names (`docs/protocol/v2/names.md`): `NamesState`, `NamesClaim`, `NamesSetFindable`, `NamesRelease`,
  `NamesSearch`, `NamesAdd`, `NamesOfContact`, `NamesCheckContact`, `NamesSetWeekly`, with the desktop's signatures.
  Until the core has them `NamesState` answers `available: false`, the page shows nothing of names, and the rest
  are refused.
- Links from other apps: the manifest takes `echofog://` by VIEW (not the https page of an invitation: the system gives
  a web link to an app only when the app has verified the site). The host keeps one link (plain printable ASCII, up to
  16 KiB) and the page reads it with the host request `link.start` (the page's `TakeStartLink`), once; a link that
  reaches the open app comes as the event `link:open` with the text, and the page then drops the host's copy with
  `link.start`. The page only opens its link dialog, which says what the link is: nothing is done before the person
  presses a button there, and what that button calls still asks in the host's own dialog (the `*` names above).

Events: `conv:change` is a signal (`ref`, `rev`, `reload`, `ids`); `lib/android/bridge.js` reads the row with
`ChatList` and the messages with `ChatMessage` and gives the screens the desktop's payload. `v2:link` carries
nothing. `message:state` (`peer_id`, `id`, `state`, and
`reason` for `stale` and `expired`) comes when a message of ours moves on; `peer:state` (`peer_id`,
`online`) is looked up every 3 s while the app is in front; `group:event` carries `kind` (`requests`,
`members`, `added`, `removed`, `history`, `look`), `groupId` and, for `removed`, `reason`. `efbridge:resync`
says events may have been lost (the queue overflowed, or the app came back to the front): the adapter reads
every chat of `ChatList` again, and a screen that listens to `call:resync` gets `roster` (`GetCallRoster`) and `slots`
(`GetCallSlots`, all that are taken: a slot not among them is free).

Events of calls carry identifiers and flags only, never a text or an address: `call:incoming` and `call:missed`
(`callId`, `coordinator`, `from`, `timestamp`; only a contact rings), `call:media_slot` (`slot`, `kind`, `peer`,
`streamId`, `active`), `call:roster` (`callId`, `self`, `coordinator`, `members`, `streams`), `call:media_link`
(`up`). `from` is the person of the chat; `coordinator`, `self`, `members` and `peer` name the devices in the call, as
in the desktop. What a sender writes is checked: an invitation rings only when `callId` is `call_` and 64 hex or the id
of a voice room's door and `coordinator` is 64 hex, and the name of a stream (`streamId`, `streams`) reaches the page
only as 1–64 of `A-Z a-z 0-9 _ -`.

## A. A protocol 2 domain backend implements it (moves with the extraction)

- `backends_v2_call.go`: CallStreamStats, GetCallPath, GetCallRelays, GetCallRoster, GetCallSlots,
  GetStreamQualities→ListStreamQualities, InviteToCall, JoinRoom→SetupCallCallbacks, LeaveRoom→LeaveCall,
  ReportCallMember, RequestRelayChange, SetCallBackdrop, SetUploadCapacity, SetVADState, StartStream,
  StopScreenShare, SubmitCallAnswer, UnwatchStream, UpdateStreamQuality, WatchStream
- `backends_v2_chat.go`: ChatAttachments, ChatDelete, ChatEdit, ChatForward, ChatHistory, ChatList→ChatRows, ChatMarkRead,
  ChatMessage, ChatPin, ChatPins, ChatReact, ChatSend, ChatThread, ListSavedMessages, SaveMessage, SendMessage,
  UnsaveMessage
- `backends_v2_egress.go`: CheckProxy, GetAnonymity, GetProxySettings, SetAnonymity, SetProxySettings
- `backends_v2_file.go`: AcceptFile, CancelFile, DeclineFile, ListFileTransfers,
  OpenTransferFile→FileTransferPath, PickAndSendFile→SendFile, PickAndSendGroupFile→SendGroupFile,
  SendPickedFile→SendFile, SendPickedGroupFile→SendGroupFile, ShowTransferFile→FileTransferPath
  SendSharedFile→SendFile, SendSharedGroupFile→SendGroupFile (files another app shared: the host names the next one it kept, copies it into the outbox, asks; TakeShare / DropShare are the host's own and give the window the text and the count only, never an address)
- `app_album.go`: PickFiles, SendPickedAlbum→SendAlbum/SendGroupAlbum, TransferPicture→FileTransferPath
- `backends_v2_group.go`: AddGroupMember, ChatCategoriesSetup, ChatChannelMove, ChatChannelPlace,
  ChatChannelRemove, ChatChannelSave, ChatChannels, ChatGroupPhoto, ChatMainChannel, ChatMainChannelSave,
  ChatThreadTitle, ChatThreads, CreateGroup, DeleteGroup, GetGroupInvite, GroupFileOpen→GroupSnapshotImport,
  GroupFileSave→GroupSnapshotExport, GroupInviteContacts, GroupInviteCreate, GroupInviteRevoke, GroupInvites,
  GroupJoinDecide, GroupJoinRequests, GroupModerationLog, GroupRoleRemove, GroupRoleSave, GroupRoles,
  GroupTimeout, InspectGroupInvite, JoinGroup, LeaveGroup, ListGroupMembers, ListGroups, RemoveGroupMember,
  SetGroupRole, TransferGroupOwnership
- `backends_v2_groupcall.go`: ActiveGroupCall, EndGroupCall, EndRoomCall, KeepGroupCallAlive, KeepRoomCallAlive,
  LeaveRoomCall, StartGroupCall, StartRoomCall
- `backends_v2_net.go`: AcceptMessageRequest, BlockPeer, DeleteContact, DismissAllMessageRequests,
  DismissMessageRequest, GetAccessStatus, GetDeviceState, GetDevices, LinkDeviceScan, LinkDeviceConfirm, MakeDevicePrimary,
  GetBlockedPeers, GetContacts, GetGuardStatus, GetNetworkStatus→GetNetworkStats, JoinInvite, ParseInvite,
  RemoveJoinedPeer, RotateAccessSecret, SetAccessMode, SetContactProfile, UnblockPeer
- `backends_v2_vpn.go`: StartVPNVia
- `v2_bootstrap.go`: AddBootstrapNode, GetBootstrapNodes, RemoveBootstrapNode

## B. A `NodeApi` method with its own protocol 2 branch (moves after its domain)

- `api.go`: Lock→StopNode, Logout→StopNode, StartNode
- `api_sound.go`: ChatSoundSet, ChatSounds
- `app_contacts.go`: AddContactByKey
- `avatars.go`: GroupAvatarPose, GroupAvatars
- `backends_v2_call_door.go`: DoorAdmit, DoorDismiss, DoorKnockCancel, DoorWaiting, StartDoorRoomCall
- `backends_v2_call_overlay.go`: RollDice, SendRoomDanmaku, SendRoomScrawl, SetDiceParticipation, SetRoomSwitch
- `backends_v2_call_throw.go`: SetRoomThrows, ThrowRoomReaction
- `backends_v2_stage.go`: StageGive, StageHand, StageInfo, StageSetMode, StageTake
- `backends_v2_whisper.go`: SetWhisperLine, SetWhisperReceiveState, StartWhisper, StopWhisper, WhisperActive
- `exit_link.go`: GetExitLink, SharingNewLink
- `lan.go`: GetLANDiscovery, SetLANDiscovery, SetLANNetwork
- `net.go`: GetVPNStatus, StartVPN, StopVPN, StopVPNForSwitch
- `phone.go`: PhoneGame
- `pixelwall.go`: PixelClear, PixelExport, PixelHistory, PixelPlace, PixelSetup, PixelWall
- `report.go`: ConnectionReport
- `sharing_v2.go`: SharingApprove, SharingCloseOpen, SharingOpenFor, SharingReject, SharingRevoke
- `storage.go`: ClearMediaCache, GetStorageUsage→StorageUsage, PinFile, SetAutoDownload, SetMediaLimit, SetVoiceAutoDownload
- `tun.go`: SetKillSwitch, SetWholeComputer
- `v2_bootstrap.go`: CheckBootstrapNode, SetBootstrapNodeEnabled
- `v2_country.go`: GetCountry, SetCountry
- `v2_notices.go`: CheckForUpdate→V2Update
- `vpnhistory.go`: ClearVPNHistory, ConnectLastExit, ForgetExit, GetSavedExits, GetVPNHistory, SetExitFavorite,
  SetExitName
- `vpnmarket.go`: GetSharingStatus, ListExitNodes, StartSharing, StopSharing
- `wrapped.go`: ChatWrapped

## C. A `NodeApi` method with no protocol 2 path found (check one by one; wallet, vault and support are never listed)

- `achievements.go`: AchievementsHidden, ChatAchievements, SetAchievementsHidden
- `api.go`: AuthorizePayment→VerifyPassword, DeleteProfile→VerifyPassword, GetMyID, GetMyPubKey, Login, Recover,
  Register, TriggerPanicButton
- `password.go`: ChangePassword
- `privacy.go`: GetPrivacy, SetPrivacy
- `remember.go`: AutoUnlock→LoginRemembered, GetRememberedUnlock→RememberedUnlock, RememberUnlock
- `settings.go`: GetProtocol, GetSettings, SetProtocol, SetSettings
- `support.go`: GetOnRampURL, GetSupport, SetSupportPercent
- `ton.go`: ExportTonRecoveryPhrase, GetTonBalance, GetTonHistory, GetTonWallet, SendTon, SendUsdt
- `vault.go`: GetVault, GetVoucherEarnings, VaultCancelWithdraw, VaultDeposit, VaultExecuteWithdraw,
  VaultRequestWithdraw
- `wrapped.go`: SetWrappedHidden, WrappedHidden

## D. Not in protocol 2: the page gets "not built"; hide it on Android

- `domain call: only the pending stub`: SwitchCallRelay
- `domain net: only the pending stub`: AddRelay, GetRelayStatus, MeasureUploadCapacity, PinGuard, SetGuardMode,
  SetRelaySettings, UnpinGuard
- `exitpay.go`: GetExitPayment, PayExit, SetAutoPay, SetPayAsset
- `failover.go`: SetVPNAutoSwitch
- `vpnmarket.go`: CheckSites, GetProbeDomains, GetSiteLists, ProbeExitNode, RefreshExitNodes, SetCustomSites,
  SetExitFreePeers, SetProbeDomains

## E. Desktop `App` only (files, profiles, logs, updates): the Android host answers or the screen hides it

- `app.go`: GetProfiles, IsRegistered, SelectProfile
- `app_achieve.go`: SaveAchievementCard
- `app_autostart.go`: GetAutostart, SetAutostart
- `app_booth.go`: BoothSavePNG, BoothSnap, DiscardBooth, ExportBooth, SendBoothToChat
- `app_exit_share.go`: SaveExitQR
- `app_files.go`: IsRiskyFile, OpenDownloadDir
- `app_filetickets.go`: OfferDroppedFiles
- `app_groups.go`: GroupFilePick
- `app_identity.go`: CheckRecoveryPhrase
- `app_links.go`: TakeStartLink
- `app_logs.go`: ExportLogs, GetLogs, GetLogsText, SaveConnectionReport, SaveStreamLog
- `app_net.go`: KillSwitchHeld, ReleaseKillSwitch
- `app_rewind.go`: ClipChunk, DiscardClip, ExportStreamClip, ReturnStreamLive, RewindStreamBack, SendClipToChat,
  StreamRewindStatus
- `app_saved.go`: SaveTextFile
- `app_screen.go`: GetScreenPreviews, ListScreenSources, NativeScreenAvailable, NativeScreenStats,
  StartNativeScreen, StartNativeScreenAudio, StopNativeScreen, UpdateNativeScreen
- `app_uilog.go`: LogUI
- `app_unlock.go`: ForgetUnlock
- `app_update.go`: AppVersion
- `crash.go`: ForgetLastCrash, LastCrash, SaveCrashReport
- `features.go`: GetFeatures, SetFeatures
