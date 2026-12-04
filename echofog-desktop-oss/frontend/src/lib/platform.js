// What the Android app cannot do yet is not offered there: a button that could only answer "not available on
// Android yet" is not shown (E19-5). Take a name out of the list when the phone learns it.
export const NOT_ON_PHONE = [
  'videoCall', // a call with the camera
  'groupCall', // calls of groups and voice rooms
  'fileStore', // keeping a received file out of the clean-up
  'saved', // saved messages, a message saved as a file
  'notify', // the notification settings of a chat
  'sounds', // the sound pack of a space
  'wall', // the pixel wall
  'phoneGame', // starting a telephone game
  'deleteSpace', // deleting a space for everybody (leaving one works)
  'inviteFile', // an invitation as a file
  'saveCard', // an achievement or recap card as a picture
  'lan', // contacts nearby on the local network
  'protocol', // choosing the protocol version: the phone speaks 2 only
  'anon', // the anonymous mode
  'proxy', // a proxy or Tor
];

/** True in the Android app. */
export const onPhone = () => typeof window !== 'undefined' && !!window.__efandroid;

/** True where the app can do `what`. Android is told apart by what boot.js puts there. */
export const offers = (what) => typeof window === 'undefined' || !window.__efandroid || !NOT_ON_PHONE.includes(what);

/**
 * Backend names the window calls and the phone does not answer (test/phone-names.test.mjs reads this: a name in
 * neither this table nor the phone's list is a red test). The keys of NOT_ON_PHONE are features whose way in is
 * not offered there; 'vpn' and 'wallet' are sections the phone does not have; 'host' is done by the app's own
 * screens; 'desktop' belongs to a computer. 'later' is a known gap: its part of the window may still answer
 * "not available on Android yet". Take a name out when the phone learns it.
 */
export const NAMES_NOT_ON_PHONE = split({
  calls:
    'ActiveGroupCall CallStreamStats ChatVoiceRoster ClipChunk DiscardClip DoorAdmit DoorDismiss ' +
    'DoorKnockCancel DoorWaiting EndGroupCall EndRoomCall ExportStreamClip GetCallPath GetCallRelays ' +
    'GetCallRoster GetCallSlots GetScreenPreviews GetStreamQualities GroupAvatarPose GroupAvatars ' +
    'InviteToCall JoinRoom KeepGroupCallAlive KeepRoomCallAlive LeaveRoom LeaveRoomCall ' +
    'ListScreenSources NativeScreenAvailable NativeScreenStats RebuildCallBridge ReportCallMember ' +
    'RequestCallKeyframe RequestRelayChange RestartCallBridge ReturnStreamLive RewindStreamBack ' +
    'RollDice SaveStreamLog SendClipToChat SendRoomDanmaku SendRoomScrawl SetCallBackdrop ' +
    'SetDiceParticipation SetRoomSwitch SetRoomThrows SetUploadCapacity SetVADState SetWhisperLine ' +
    'SetWhisperReceiveState StageGive StageHand StageInfo StageSetMode StageTake StartDoorRoomCall ' +
    'StartGroupCall StartNativeScreen StartNativeScreenAudio StartRoomCall StartStream StartWhisper ' +
    'StopScreenShare StopWhisper StreamRewindStatus SubmitCallAnswer SwitchCallRelay ThrowRoomReaction ' +
    'UnwatchStream UpdateNativeScreen UpdateStreamQuality WatchStream WhisperActive',
  fileStore:
    'PinFile',
  saved:
    'ListSavedMessages SaveMessage SaveTextFile UnsaveMessage',
  notify:
    'ChatMutedUntil ChatNotify SetChatMutedUntil SetChatNotify',
  sounds:
    'ChatSoundSet ChatSounds',
  wall:
    'PixelClear PixelExport PixelHistory PixelPlace PixelSetup PixelWall',
  phoneGame:
    'PhoneGame',
  deleteSpace:
    'DeleteGroup',
  inviteFile:
    'GroupFileSave',
  saveCard:
    'SaveAchievementCard',
  lan:
    'GetLANDiscovery SetLANDiscovery',
  protocol:
    'SetProtocol',
  anon:
    'GetAnonymity SetAnonymity',
  proxy:
    'CheckProxy GetProxySettings SetProxySettings',
  vpn:
    'CheckSites ClearVPNHistory ConnectLastExit ForgetExit GetExitLink GetExitPayment GetGuardStatus ' +
    'GetProbeDomains GetSavedExits GetSharingStatus GetSiteLists GetVPNHistory GetVPNStatus ' +
    'GetVoucherEarnings KillSwitchHeld ListExitNodes MeasureUploadCapacity PayExit PinGuard ' +
    'ProbeExitNode RefreshExitNodes ReleaseKillSwitch SaveExitQR SendMessage SetAutoPay SetCustomSites ' +
    'SetExitFavorite SetExitFreePeers SetExitName SetGuardMode SetKillSwitch SetPayAsset ' +
    'SetProbeDomains SetVPNAutoSwitch SetWholeComputer SharingApprove SharingCloseOpen SharingNewLink ' +
    'SharingOpenFor SharingReject SharingRevoke StartSharing StartVPN StartVPNVia StopSharing StopVPN ' +
    'StopVPNForSwitch UnpinGuard',
  wallet:
    'AuthorizePayment ExportTonRecoveryPhrase GetOnRampURL GetSupport GetTonBalance GetTonHistory ' +
    'GetTonWallet GetVault SendTon SendUsdt SetSupportPercent VaultCancelWithdraw VaultDeposit ' +
    'VaultExecuteWithdraw VaultRequestWithdraw',
  host:
    'ChangePassword CheckRecoveryPhrase DeleteProfile ForgetUnlock GetRememberedUnlock Lock Login ' +
    'Logout Recover Register RememberUnlock TriggerPanicButton ' +
    // choosing, opening and saving a file: the host's own dialogs (E19-PHONE-FILES-1b)
    'OpenTransferFile PickAndSendFile PickAndSendGroupFile ShowTransferFile',
  desktop:
    'AppVersion CheckForUpdate ForgetLastCrash GetAutostart GetDeviceGuard GroupFileOpen GroupFilePick ' +
    'LastCrash OpenDownloadDir OpenLogFolder SaveCrashReport SetAutostart SetDeviceGuard SetWindowOpen ' +
    'TakeStartLink ' +
    // files dropped on the window
    'OfferDroppedFiles SendPickedFile SendPickedGroupFile',
  later:
    'AchievementsHidden AddContactFromSpace AddRelay AllowContactFromSpaces BuildDevReport ' +
    'ChatAchievements ChatSendVoice ChatVoiceClip ChatWrapped ClearMediaCache ' +
    'ConnectionReport DismissAllMessageRequests ExportLogs GetLogs GetLogsText PickFiles SendPickedAlbum ' +
    'GetRelayStatus GetSettings GetStorageUsage LogUI PutGroupLookFile RemoveJoinedPeer ' +
    'RotateAccessSecret SaveConnectionReport SetAccessMode SetAchievementsHidden ' +
    'SetAllowContactFromSpaces SetAutoDownload SetBootstrapNodeEnabled SetMediaLimit SetOwnProfile ' +
    'SetRelaySettings SetSettings SetVoiceAutoDownload SetWrappedHidden ShowDevReport ' +
    'TransferPicture WrappedHidden',
});

function split(groups) {
  return Object.fromEntries(Object.entries(groups).map(([key, names]) => [key, names.split(' ')]));
}
