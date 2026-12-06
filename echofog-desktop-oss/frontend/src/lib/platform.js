// What the Android app cannot do yet is not offered there: a button that could only answer "not available on
// Android yet" is not shown (E19-5). Take a name out of the list when the phone learns it.
export const NOT_ON_PHONE = [
  'videoCall', // a call with the camera
  'fileStore', // keeping a received file out of the clean-up
  'notify', // the notification settings of a chat
  'accountCopy', // a copy of the account: the file dialogs of the phone are not there yet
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
  'volunteer', // a mail server for others: a phone holds none
  'signOut', // signing out: the phone has one account, opened by the host
  'achievements', // the count of achievements and the recap of a group
];

/** True in the Android app. */
export const onPhone = () => typeof window !== 'undefined' && !!window.__efandroid;

/**
 * A text with the hint of a key left out where there is no keyboard: " · Ctrl+B", " (Ctrl+F)", "Ctrl+Alt+3".
 * A phone has none; the text is returned as it is elsewhere.
 */
export const keyHint = (text) => {
  const s = String(text ?? '');
  if (!onPhone()) return s;
  return s.replace(/\s*[·(]\s*(?:Ctrl|⌘|Cmd)[^)·]*\)?/g, '').trim();
};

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
  videoCall:
    'CallCatchUpView CallStreamStats ClipChunk DiscardClip ExportStreamClip GetScreenPreviews ' +
    'GetStreamQualities ListScreenSources NativeScreenAvailable NativeScreenStats ReturnStreamLive ' +
    'RewindStreamBack SaveStreamLog SendClipToChat StartNativeScreen StartNativeScreenAudio StartStream ' +
    'StopScreenShare StreamRewindStatus UnwatchStream UpdateNativeScreen UpdateStreamQuality WatchStream',
  fileStore:
    'PinFile',
  notify:
    'ChatMutedUntil ChatNotify SetChatMutedUntil SetChatNotify',
  accountCopy:
    'AccountCopyOpen AccountCopyPick AccountCopySave',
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
  volunteer:
    'GetVolunteer CheckVolunteer SetVolunteer',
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
    // opening a received file in another program: the phone only keeps it (ShowTransferFile)
    'OpenTransferFile',
  desktop:
    'AppVersion CheckForUpdate ForgetLastCrash GetAutostart GetDeviceGuard GroupFileOpen GroupFilePick ' +
    'LastCrash OpenDownloadDir OpenLogFolder SaveCrashReport SetAutostart SetDeviceGuard SetWindowOpen ' +
    'TakeStartLink TakeShare DropShare ' +
    // the report for the developer is a zip on a computer; the window does not offer it on a phone (DevReport.svelte)
    'BuildDevReport ShowDevReport ' +
    'GetHidePresence RevokePublicLink SetHidePresence ' +
    // files dropped on the window
    'OfferDroppedFiles',
  later:
    // calls of groups and voice rooms work (PHONE-GROUP-CALL-1); the door of a room, the stage, whispers, dice, reactions and
    // drawings of a room stay closed
    'DoorAdmit DoorDismiss DoorKnockCancel DoorWaiting GroupAvatarPose GroupAvatars RollDice SendRoomDanmaku SendRoomScrawl ' +
    'SetDiceParticipation SetRoomSwitch SetRoomThrows SetWhisperLine SetWhisperReceiveState StageGive StageHand StageInfo ' +
    'StageSetMode StageTake StartDoorRoomCall StartWhisper StopWhisper ThrowRoomReaction WhisperActive ' +
    'GetCallPath GetCallRelays ReportCallMember RequestRelayChange SetCallBackdrop SetUploadCapacity SetVADState SwitchCallRelay ' +
    'AchievementsHidden AddRelay ' +
    'ChatAchievements ChatWrapped ' +
    'DismissAllMessageRequests ' +
    'GetRelayStatus PutGroupLookFile RemoveJoinedPeer ' +
    'RotateAccessSecret SetAccessMode SetAchievementsHidden ' +
    'SetBootstrapNodeEnabled ' +
    'SetRelaySettings SetWrappedHidden ' +
    'TransferPicture WrappedHidden',
});

/**
 * Names the Android host answers itself, in its own dialogs, before the call reaches the core (Bridge.java): choosing
 * a file to send, and keeping a received one where the user chooses (E19-PHONE-FILES-1b), and keeping or sharing the log and the connection report
 * (PHONE-SETTINGS-1). The core has no such name.
 */
export const NAMES_ANSWERED_BY_HOST = ['PickAndSendFile', 'PickAndSendGroupFile', 'ShowTransferFile', 'ExportLogs', 'SaveConnectionReport',
  'SendSharedFile', 'SendSharedGroupFile', 'PickFiles', 'SendPickedAlbum', 'SendPickedFile', 'SendPickedGroupFile', 'SaveTextFile'];

function split(groups) {
  return Object.fromEntries(Object.entries(groups).map(([key, names]) => [key, names.split(' ')]));
}
