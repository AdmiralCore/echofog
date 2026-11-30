# Android bridge contract: the names the frontend calls

Appendix to [android-client.md](android-client.md) §2. Snapshot of 2026-11-30 (branch `pilot3-cand9`, 39ed7ff5).
`Name→Other`: the desktop method `App.Name` calls `NodeApi.Other`. Made by a one-off static pass over
`frontend/src` (without `dev/` and tests), `echofog-desktop-oss/*.go` and `pkg/api/node`: group A means a
protocol 2 backend declares the method, not that every input of it works. Re-check a name when it is listed.
The headings inside a group are the file that holds the code.

| Group | Names |
|---|---|
| A | 97 |
| B | 57 |
| C | 47 |
| D | 22 |
| E | 37 |
| all | 260 |

## A. A protocol 2 domain backend implements it (moves with the extraction)

- `backends_v2_call.go`: GetCallPath, GetCallRelays, GetCallRoster, SetCallBackdrop, SetUploadCapacity
- `backends_v2_chat.go`: ChatAttachments, ChatDelete, ChatEdit, ChatHistory, ChatList→ChatRows, ChatMarkRead,
  ChatMessage, ChatPin, ChatPins, ChatReact, ChatSend, ChatThread, ListSavedMessages, SaveMessage, SendMessage,
  UnsaveMessage
- `backends_v2_egress.go`: CheckProxy, GetAnonymity, GetProxySettings, SetAnonymity, SetProxySettings
- `backends_v2_file.go`: AcceptFile, CancelFile, DeclineFile, ListFileTransfers,
  OpenTransferFile→FileTransferPath, PickAndSendFile→SendFile, PickAndSendGroupFile→SendGroupFile,
  SendPickedFile→SendFile, SendPickedGroupFile→SendGroupFile, ShowTransferFile→FileTransferPath
- `backends_v2_group.go`: AddGroupMember, ChatCategoriesSetup, ChatChannelMove, ChatChannelPlace,
  ChatChannelRemove, ChatChannelSave, ChatChannels, ChatGroupPhoto, ChatMainChannel, ChatMainChannelSave,
  ChatThreadTitle, ChatThreads, CreateGroup, DeleteGroup, GetGroupInvite, GroupFileOpen→GroupSnapshotImport,
  GroupFileSave→GroupSnapshotExport, GroupInviteContacts, GroupInviteCreate, GroupInviteRevoke, GroupInvites,
  GroupJoinDecide, GroupJoinRequests, GroupModerationLog, GroupRoleRemove, GroupRoleSave, GroupRoles,
  GroupTimeout, InspectGroupInvite, JoinGroup, LeaveGroup, ListGroupMembers, RemoveGroupMember, SetGroupRole,
  TransferGroupOwnership
- `backends_v2_groupcall.go`: ActiveGroupCall, EndRoomCall, KeepGroupCallAlive, KeepRoomCallAlive,
  LeaveRoomCall, StartGroupCall, StartRoomCall
- `backends_v2_net.go`: AcceptMessageRequest, BlockPeer, DeleteContact, DismissMessageRequest, GetAccessStatus,
  GetBlockedPeers, GetContacts, GetGuardStatus, GetNetworkStatus→GetNetworkStats, JoinInvite, ParseInvite,
  RemoveJoinedPeer, RotateAccessSecret, SetAccessMode, SetContactProfile, UnblockPeer
- `v2_bootstrap.go`: AddBootstrapNode, GetBootstrapNodes, RemoveBootstrapNode

## B. A `NodeApi` method with its own protocol 2 branch (moves after its domain)

- `api.go`: Lock→StopNode, Logout→StopNode
- `api_sound.go`: ChatSoundSet, ChatSounds
- `backends_v2_call_door.go`: DoorAdmit, DoorDismiss, DoorKnockCancel, DoorWaiting, StartDoorRoomCall
- `backends_v2_call_overlay.go`: RollDice, SendRoomDanmaku, SendRoomScrawl, SetDiceParticipation, SetRoomSwitch
- `backends_v2_call_throw.go`: SetRoomThrows, ThrowRoomReaction
- `backends_v2_stage.go`: StageHand, StageInfo, StageSetMode
- `exit_link.go`: GetExitLink, SharingNewLink
- `lan.go`: SetLANDiscovery
- `net.go`: GetVPNStatus, StartVPN, StopVPN, StopVPNForSwitch
- `phone.go`: PhoneGame
- `pixelwall.go`: PixelClear, PixelExport, PixelHistory, PixelPlace, PixelSetup, PixelWall
- `report.go`: ConnectionReport
- `sharing_v2.go`: SharingApprove, SharingCloseOpen, SharingOpenFor, SharingReject, SharingRevoke
- `tun.go`: SetKillSwitch, SetWholeComputer
- `v2_bootstrap.go`: CheckBootstrapNode, SetBootstrapNodeEnabled
- `v2_country.go`: GetCountry, SetCountry
- `vpnhistory.go`: ClearVPNHistory, ConnectLastExit, ForgetExit, GetSavedExits, GetVPNHistory, SetExitFavorite,
  SetExitName
- `vpnmarket.go`: GetSharingStatus, ListExitNodes, StartSharing, StopSharing
- `wrapped.go`: ChatWrapped

## C. A `NodeApi` method with no direct protocol 2 path found (check one by one; wallet, vault and support are never listed)

- `achievements.go`: AchievementsHidden, ChatAchievements, SetAchievementsHidden
- `api.go`: AuthorizePayment→VerifyPassword, DeleteProfile→VerifyPassword, GetMyID, GetMyPubKey, Login, Recover,
  Register, StartNode, TriggerPanicButton
- `backends_v2_stage.go`: StageGive, StageTake
- `lan.go`: GetLANDiscovery
- `password.go`: ChangePassword
- `privacy.go`: GetPrivacy, SetPrivacy
- `remember.go`: AutoUnlock→LoginRemembered, GetRememberedUnlock→RememberedUnlock, RememberUnlock
- `settings.go`: GetProtocol, GetSettings, SetProtocol, SetSettings
- `storage.go`: ClearMediaCache, GetStorageUsage→StorageUsage, PinFile, SetAutoDownload, SetMediaLimit
- `support.go`: GetOnRampURL, GetSupport, SetSupportPercent
- `ton.go`: ExportTonRecoveryPhrase, GetTonBalance, GetTonHistory, GetTonWallet, SendTon, SendUsdt
- `vault.go`: GetVault, GetVoucherEarnings, VaultCancelWithdraw, VaultDeposit, VaultExecuteWithdraw,
  VaultRequestWithdraw
- `wrapped.go`: SetWrappedHidden, WrappedHidden

## D. Not in protocol 2: the page gets "not built"; hide it on Android

- `domain call: only the pending stub`: SwitchCallRelay
- `domain net: only the pending stub`: AddRelay, GetRelayStatus, MeasureUploadCapacity, PinGuard, SetGuardMode,
  SetRelaySettings, StartVPNVia, UnpinGuard
- `exitpay.go`: GetExitPayment, PayExit, SetAutoPay, SetPayAsset
- `failover.go`: SetVPNAutoSwitch
- `vpnmarket.go`: CheckSites, GetProbeDomains, GetSiteLists, ProbeExitNode, RefreshExitNodes, SetCustomSites,
  SetExitFreePeers, SetProbeDomains

## E. Desktop `App` only (files, profiles, logs, updates): the Android host answers or the screen hides it

- `app.go`: GetProfiles, IsRegistered, SelectProfile
- `app_achieve.go`: SaveAchievementCard
- `app_autostart.go`: GetAutostart, SetAutostart
- `app_contacts.go`: AddContactByKey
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
- `app_uilog.go`: LogUI
- `app_unlock.go`: ForgetUnlock
- `app_update.go`: AppVersion, CheckForUpdate
- `crash.go`: ForgetLastCrash, LastCrash, SaveCrashReport
- `features.go`: GetFeatures
