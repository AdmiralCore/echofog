# NodeApi: карта методов и доменов

Документ задачи T11.1a. Фасад десктопа — `pkg/api/node.NodeApi` (`api.go`). Здесь перечислены
все экспортированные методы, домен, к которому метод относится, бэкенд, которому метод
делегирует после переноса (пусто — метод ещё на фасаде), и то, дотягивается ли он до
сети v1 (swarm, транспорт, службы, доступ, DHT, relay, выход). Колонка `.node.*` — число
обращений к полю `NodeApi.node` в теле метода; `.node.Swarm` — из них к `node.Swarm`.

Домены задают бэкенды (`backends.go`): `netBackend`, `contactBackend`, `chatBackend`,
`groupBackend`, `fileBackend`, `callBackend`, `vpnBackend`. Кошелёк, профиль, пароль,
настройки, обновления и отчёты остаются локальными: это хранилище v1, а не сеть.

При `protocol: 2` выбранные сетевые бэкенды — `v2PendingBackend`: каждый метод с результатом
`error` возвращает `ErrV2NotBuilt` («v2 ещё не собран»); метод без `error` возвращает нулевое
значение. Методы доменов «сеть и доступ» и «контакты» с T11.1b, «чаты», «группы и каналы» и
«файлы» с T11.1c, «звонки и стримы» с T11.1d — делегаты своих бэкендов (`v1NetBackend`/
`v1ContactBackend`/`v1ChatBackend`/`v1GroupBackend`/`v1FileBackend`/`v1CallBackend` при
`protocol: 1`, `v2PendingBackend` при `protocol: 2`) и своей проверки режима не делают. Остальной
сетевой домен (VPN) до T11.1e по-прежнему сам проверяет режим (`NodeApi.v2Unavailable`) и после
переноса станет таким же делегатом.

Всего экспортированных методов: **244**. В их телах обращений `.node.*`: **282**, из них к `.node.Swarm`: **42**. По всему пакету `pkg/api/node` (334 методов `NodeApi`, включая неэкспортированные помощники; без `_test.go`): **438** обращений `.node.*`, из них **87** к `.node.Swarm` (с `_test.go` — 449 и 88; в задаче указаны 417/88 — расхождение в подсчёте, см. примечание 5).

Обозначения: «сеть v1» — да, если метод доходит до v1 swarm/транспорта/служб/доступа/
DHT/relay/выхода; нет — если работает только с локальным хранилищем. Кошелёк ходит в TON
по HTTP, но не через сеть v1, поэтому в колонке стоит «нет» (см. примечание под таблицей).
«Нет» не значит, что метод доступен при `protocol: 2`: он может принадлежать сетевому домену,
который выключен целиком, и тогда тоже отвечает `ErrV2NotBuilt`.

| Метод | Домен | Бэкенд | Сеть v1 | `.node.*` | `.node.Swarm` |
|---|---|---|---:|---:|---:|
| `ActiveGroupCall` | звонки и стримы | v1CallBackend | да | 0 | 0 |
| `CallStreamStats` | звонки и стримы | v1CallBackend | да | 2 | 0 |
| `CaptureRTPBudget` | звонки и стримы | v1CallBackend | нет | 0 | 0 |
| `EndGroupCall` | звонки и стримы | v1CallBackend | да | 0 | 0 |
| `EndRoomCall` | звонки и стримы | v1CallBackend | да | 0 | 0 |
| `GetCallManager` | звонки и стримы | v1CallBackend | да | 1 | 0 |
| `GetCallPath` | звонки и стримы | v1CallBackend | да | 0 | 0 |
| `GetCallRelays` | звонки и стримы | v1CallBackend | да | 0 | 0 |
| `GetCallRoster` | звонки и стримы | v1CallBackend | да | 3 | 0 |
| `GetCallSlots` | звонки и стримы | v1CallBackend | да | 2 | 0 |
| `InviteToCall` | звонки и стримы | v1CallBackend | да | 2 | 0 |
| `JoinCall` | звонки и стримы | v1CallBackend | да | 7 | 0 |
| `KeepGroupCallAlive` | звонки и стримы | v1CallBackend | да | 0 | 0 |
| `KeepRoomCallAlive` | звонки и стримы | v1CallBackend | да | 0 | 0 |
| `LeaveCall` | звонки и стримы | v1CallBackend | да | 2 | 0 |
| `LeaveRoomCall` | звонки и стримы | v1CallBackend | да | 0 | 0 |
| `ListStreamQualities` | звонки и стримы | v1CallBackend | нет | 0 | 0 |
| `PublishCaptureRTP` | звонки и стримы | v1CallBackend | да | 2 | 0 |
| `ReportCallMember` | звонки и стримы | v1CallBackend | да | 2 | 0 |
| `RequestRelayChange` | звонки и стримы | v1CallBackend | да | 2 | 0 |
| `SetCallBackdrop` | звонки и стримы | v1CallBackend | да | 2 | 0 |
| `SetCaptureEncoder` | звонки и стримы | v1CallBackend | да | 2 | 0 |
| `SetDisplayRate` | звонки и стримы | v1CallBackend | да | 2 | 0 |
| `SetUploadCapacity` | звонки и стримы | v1CallBackend | да | 2 | 0 |
| `SetVADState` | звонки и стримы | v1CallBackend | да | 2 | 0 |
| `SetupCallCallbacks` | звонки и стримы | v1CallBackend | да | 2 | 0 |
| `SetupCallMediaCallbacks` | звонки и стримы | v1CallBackend | да | 2 | 0 |
| `SetupStreamInfoCallback` | звонки и стримы | v1CallBackend | да | 2 | 0 |
| `StartGroupCall` | звонки и стримы | v1CallBackend | да | 0 | 0 |
| `StartRoomCall` | звонки и стримы | v1CallBackend | да | 0 | 0 |
| `StartScreenShare` | звонки и стримы | v1CallBackend | да | 2 | 0 |
| `StartStream` | звонки и стримы | v1CallBackend | да | 2 | 0 |
| `StopScreenShare` | звонки и стримы | v1CallBackend | да | 2 | 0 |
| `SubmitCallAnswer` | звонки и стримы | v1CallBackend | да | 2 | 0 |
| `SwitchCallRelay` | звонки и стримы | v1CallBackend | да | 0 | 0 |
| `UnwatchStream` | звонки и стримы | v1CallBackend | да | 2 | 0 |
| `UpdateStreamQuality` | звонки и стримы | v1CallBackend | да | 2 | 0 |
| `WatchStream` | звонки и стримы | v1CallBackend | да | 2 | 0 |
| `ChatAttachments` | чаты | v1ChatBackend | да | 0 | 0 |
| `ChatDelete` | чаты | v1ChatBackend | да | 0 | 0 |
| `ChatEdit` | чаты | v1ChatBackend | да | 0 | 0 |
| `ChatForward` | чаты | v1ChatBackend | да | 0 | 0 |
| `ChatHistory` | чаты | v1ChatBackend | да | 0 | 0 |
| `ChatMarkRead` | чаты | v1ChatBackend | да | 0 | 0 |
| `ChatMessage` | чаты | v1ChatBackend | да | 0 | 0 |
| `ChatPin` | чаты | v1ChatBackend | да | 0 | 0 |
| `ChatPins` | чаты | v1ChatBackend | да | 0 | 0 |
| `ChatReact` | чаты | v1ChatBackend | да | 0 | 0 |
| `ChatRows` | чаты | v1ChatBackend | да | 1 | 0 |
| `ChatSend` | чаты | v1ChatBackend | да | 0 | 0 |
| `ChatSendVoice` | чаты | v1ChatBackend | да | 0 | 0 |
| `ChatVoiceClip` | чаты | v1ChatBackend | да | 0 | 0 |
| `ChatThread` | чаты | v1ChatBackend | да | 0 | 0 |
| `Conversations` | чаты | v1ChatBackend | да | 0 | 0 |
| `GetMessages` | чаты | v1ChatBackend | да | 3 | 0 |
| `ListSavedMessages` | чаты | v1ChatBackend | да | 2 | 0 |
| `MessageHandler` | чаты | v1ChatBackend | да | 2 | 0 |
| `OnMessageState` | чаты | v1ChatBackend | да | 2 | 0 |
| `ResetEncryptionSession` | чаты | v1ChatBackend | да | 2 | 0 |
| `SaveMessage` | чаты | v1ChatBackend | да | 2 | 0 |
| `SendMessage` | чаты | v1ChatBackend | да | 2 | 0 |
| `SubscribeConversations` | чаты | v1ChatBackend | нет | 0 | 0 |
| `UnsaveMessage` | чаты | v1ChatBackend | да | 2 | 0 |
| `AcceptMessageRequest` | контакты | v1ContactBackend | да | 0 | 0 |
| `BanContact` | контакты | v1ContactBackend | да | 0 | 0 |
| `BlockPeer` | контакты | v1ContactBackend | да | 0 | 0 |
| `CanRing` | контакты | v1ContactBackend | да | 1 | 0 |
| `DeleteContact` | контакты | v1ContactBackend | да | 2 | 0 |
| `DismissAllMessageRequests` | контакты | v1ContactBackend | да | 0 | 0 |
| `DismissMessageRequest` | контакты | v1ContactBackend | да | 0 | 0 |
| `GetBlockedPeers` | контакты | v1ContactBackend | да | 0 | 0 |
| `GetContacts` | контакты | v1ContactBackend | да | 2 | 0 |
| `GetMessageRequests` | контакты | v1ContactBackend | да | 0 | 0 |
| `NewContact` | контакты | v1ContactBackend | да | 2 | 0 |
| `SetContactProfile` | контакты | v1ContactBackend | да | 0 | 0 |
| `UnblockPeer` | контакты | v1ContactBackend | да | 0 | 0 |
| `AcceptFile` | файлы | v1FileBackend | да | 0 | 0 |
| `CancelFile` | файлы | v1FileBackend | да | 0 | 0 |
| `DeclineFile` | файлы | v1FileBackend | да | 0 | 0 |
| `DownloadDir` | файлы | v1FileBackend | нет | 1 | 0 |
| `FileTransferPath` | файлы | v1FileBackend | да | 0 | 0 |
| `GetFileTransfer` | файлы | v1FileBackend | да | 0 | 0 |
| `ListFileTransfers` | файлы | v1FileBackend | да | 0 | 0 |
| `OnFileTransfer` | файлы | v1FileBackend | да | 2 | 0 |
| `SendAlbum` | файлы | v1FileBackend | нет | 0 | 0 |
| `SendFile` | файлы | v1FileBackend | да | 1 | 0 |
| `SendGroupAlbum` | файлы | v1FileBackend | нет | 0 | 0 |
| `SendGroupFile` | файлы | v1FileBackend | да | 0 | 0 |
| `AddGroupMember` | группы и каналы | v1GroupBackend | да | 0 | 0 |
| `AllowContactFromSpaces` | группы и каналы | v1GroupBackend | нет | 0 | 0 |
| `SetAllowContactFromSpaces` | группы и каналы | v1GroupBackend | нет | 0 | 0 |
| `SetOwnProfile` | группы и каналы | v1GroupBackend | нет | 0 | 0 |
| `ChatCategoriesSetup` | группы и каналы | v1GroupBackend | да | 0 | 0 |
| `ChatChannelMove` | группы и каналы | v1GroupBackend | да | 0 | 0 |
| `ChatChannelPlace` | группы и каналы | v1GroupBackend | да | 0 | 0 |
| `ChatChannelRemove` | группы и каналы | v1GroupBackend | да | 0 | 0 |
| `ChatChannelSave` | группы и каналы | v1GroupBackend | да | 0 | 0 |
| `ChatChannels` | группы и каналы | v1GroupBackend | да | 0 | 0 |
| `ChatGroupPhoto` | группы и каналы | v1GroupBackend | да | 0 | 0 |
| `ChatMainChannel` | группы и каналы | v1GroupBackend | да | 0 | 0 |
| `ChatMainChannelSave` | группы и каналы | v1GroupBackend | да | 0 | 0 |
| `ChatThreadTitle` | группы и каналы | v1GroupBackend | да | 0 | 0 |
| `ChatThreads` | группы и каналы | v1GroupBackend | да | 0 | 0 |
| `CreateGroup` | группы и каналы | v1GroupBackend | да | 0 | 0 |
| `DeleteGroup` | группы и каналы | v1GroupBackend | да | 0 | 0 |
| `GetGroupInvite` | группы и каналы | v1GroupBackend | да | 0 | 0 |
| `GetGroupMessages` | группы и каналы | v1GroupBackend | да | 0 | 0 |
| `GroupInviteContacts` | группы и каналы | v1GroupBackend | да | 0 | 0 |
| `GroupInviteCreate` | группы и каналы | v1GroupBackend | да | 0 | 0 |
| `GroupInviteRevoke` | группы и каналы | v1GroupBackend | да | 0 | 0 |
| `GroupInvites` | группы и каналы | v1GroupBackend | да | 0 | 0 |
| `GroupJoinDecide` | группы и каналы | v1GroupBackend | да | 0 | 0 |
| `GroupJoinRequests` | группы и каналы | v1GroupBackend | да | 0 | 0 |
| `GroupModerationLog` | группы и каналы | v1GroupBackend | да | 0 | 0 |
| `GroupRoleRemove` | группы и каналы | v1GroupBackend | да | 0 | 0 |
| `GroupRoleSave` | группы и каналы | v1GroupBackend | да | 0 | 0 |
| `GroupRoles` | группы и каналы | v1GroupBackend | да | 0 | 0 |
| `GroupSnapshotExport` | группы и каналы | v1GroupBackend | да | 0 | 0 |
| `GroupSnapshotImport` | группы и каналы | v1GroupBackend | да | 0 | 0 |
| `GroupTimeout` | группы и каналы | v1GroupBackend | да | 0 | 0 |
| `InspectGroupInvite` | группы и каналы | v1GroupBackend | да | 0 | 0 |
| `JoinGroup` | группы и каналы | v1GroupBackend | да | 0 | 0 |
| `LeaveGroup` | группы и каналы | v1GroupBackend | да | 0 | 0 |
| `ListGroupMembers` | группы и каналы | v1GroupBackend | да | 0 | 0 |
| `ListGroups` | группы и каналы | v1GroupBackend | да | 0 | 0 |
| `RemoveGroupMember` | группы и каналы | v1GroupBackend | да | 0 | 0 |
| `SendGroupMessage` | группы и каналы | v1GroupBackend | да | 0 | 0 |
| `SetGroupRole` | группы и каналы | v1GroupBackend | да | 0 | 0 |
| `SubscribeGroupEvents` | группы и каналы | v1GroupBackend | нет | 0 | 0 |
| `TransferGroupOwnership` | группы и каналы | v1GroupBackend | да | 0 | 0 |
| `AddBootstrapNode` | сеть и доступ | v1NetBackend | да | 6 | 2 |
| `AddRelay` | сеть и доступ | v1NetBackend | да | 1 | 0 |
| `CheckProxy` | сеть и доступ | v1NetBackend | да | 0 | 0 |
| `ConnectToPeer` | сеть и доступ | v1NetBackend | да | 8 | 4 |
| `CreatePass` | сеть и доступ | v1NetBackend | да | 0 | 0 |
| `DeletePass` | сеть и доступ | v1NetBackend | да | 0 | 0 |
| `ExtendPass` | сеть и доступ | v1NetBackend | да | 0 | 0 |
| `ForgetInvite` | сеть и доступ | v1NetBackend | да | 1 | 0 |
| `GetAccessStatus` | сеть и доступ | v1NetBackend | да | 6 | 1 |
| `GetAnonymity` | сеть и доступ | v1NetBackend | нет | 4 | 0 |
| `GetBootstrapNodes` | сеть и доступ | v1NetBackend | да | 3 | 2 |
| `GetGuardStatus` | сеть и доступ | v1NetBackend | да | 8 | 5 |
| `GetNetworkStats` | сеть и доступ | v1NetBackend | да | 3 | 3 |
| `GetPass` | сеть и доступ | v1NetBackend | да | 0 | 0 |
| `GetPeers` | сеть и доступ | v1NetBackend | да | 1 | 1 |
| `GetProxySettings` | сеть и доступ | v1NetBackend | нет | 4 | 0 |
| `GetRelaySettings` | сеть и доступ | v1NetBackend | нет | 2 | 0 |
| `GetRelayStatus` | сеть и доступ | v1NetBackend | да | 4 | 2 |
| `JoinInvite` | сеть и доступ | v1NetBackend | да | 3 | 1 |
| `ListPasses` | сеть и доступ | v1NetBackend | да | 0 | 0 |
| `MeasureUploadCapacity` | сеть и доступ | v1NetBackend | да | 4 | 2 |
| `OnPeerState` | сеть и доступ | v1NetBackend | да | 2 | 0 |
| `ParseInvite` | сеть и доступ | v1NetBackend | нет | 0 | 0 |
| `PeerDiscoveryHandler` | сеть и доступ | v1NetBackend | да | 1 | 0 |
| `PinGuard` | сеть и доступ | v1NetBackend | да | 7 | 2 |
| `RemoveBootstrapNode` | сеть и доступ | v1NetBackend | да | 3 | 0 |
| `RemoveJoinedPeer` | сеть и доступ | v1NetBackend | да | 1 | 0 |
| `RemovePassDevice` | сеть и доступ | v1NetBackend | да | 0 | 0 |
| `RevokePass` | сеть и доступ | v1NetBackend | да | 0 | 0 |
| `GetDeviceState` | сеть и доступ | v1NetBackend | да | 0 | 0 |
| `MakeDevicePrimary` | сеть и доступ | v1NetBackend | да | 0 | 0 |
| `RotateAccessSecret` | сеть и доступ | v1NetBackend | да | 1 | 0 |
| `SetAccessMode` | сеть и доступ | v1NetBackend | да | 4 | 1 |
| `SetAnonymity` | сеть и доступ | v1NetBackend | да | 7 | 1 |
| `SetGuardMode` | сеть и доступ | v1NetBackend | да | 5 | 2 |
| `SetProxySettings` | сеть и доступ | v1NetBackend | да | 5 | 1 |
| `SetRelaySettings` | сеть и доступ | v1NetBackend | да | 4 | 0 |
| `StartLocalDiscovery` | сеть и доступ | v1NetBackend | да | 5 | 0 |
| `StartVPNVia` | сеть и доступ | v1NetBackend | да | 8 | 5 |
| `StopLocalDiscovery` | сеть и доступ | v1NetBackend | да | 1 | 0 |
| `UnpinGuard` | сеть и доступ | v1NetBackend | да | 7 | 2 |
| `ChangePassword` | профиль, пароль, настройки | — | нет | 1 | 0 |
| `GetMyID` | профиль, пароль, настройки | — | нет | 2 | 0 |
| `GetMyPubKey` | профиль, пароль, настройки | — | нет | 2 | 0 |
| `GetPrivacy` | профиль, пароль, настройки | — | нет | 1 | 0 |
| `GetProtocol` | профиль, пароль, настройки | — | нет | 2 | 0 |
| `GetSettings` | профиль, пароль, настройки | — | нет | 2 | 0 |
| `IsRegistered` | профиль, пароль, настройки | — | нет | 1 | 0 |
| `Login` | профиль, пароль, настройки | — | нет | 1 | 0 |
| `LoginRemembered` | профиль, пароль, настройки | — | нет | 1 | 0 |
| `Recover` | профиль, пароль, настройки | — | нет | 1 | 0 |
| `Register` | профиль, пароль, настройки | — | нет | 1 | 0 |
| `RememberUnlock` | профиль, пароль, настройки | — | нет | 1 | 0 |
| `RememberedUnlock` | профиль, пароль, настройки | — | нет | 1 | 0 |
| `SetPrivacy` | профиль, пароль, настройки | — | нет | 3 | 0 |
| `SetProtocol` | профиль, пароль, настройки | — | нет | 3 | 0 |
| `SetSettings` | профиль, пароль, настройки | — | нет | 3 | 0 |
| `StartNode` | профиль, пароль, настройки | — | да | 4 | 0 |
| `StopNode` | профиль, пароль, настройки | — | да | 1 | 0 |
| `TriggerPanicButton` | профиль, пароль, настройки | — | нет | 1 | 0 |
| `VerifyPassword` | профиль, пароль, настройки | — | нет | 1 | 0 |
| `ConnectionReport` | логи и отчёты | — | да | 9 | 3 |
| `CheckSites` | VPN, рынок и оплата выхода | — | да | 2 | 1 |
| `ClearVPNHistory` | VPN, рынок и оплата выхода | — | нет | 0 | 0 |
| `ConnectLastExit` | VPN, рынок и оплата выхода | — | да | 0 | 0 |
| `ForgetExit` | VPN, рынок и оплата выхода | — | нет | 0 | 0 |
| `GetExitFreePeers` | VPN, рынок и оплата выхода | — | нет | 0 | 0 |
| `GetExitGatewayStatus` | VPN, рынок и оплата выхода | — | да | 3 | 0 |
| `GetExitLink` | VPN, рынок и оплата выхода | — | нет | 0 | 0 |
| `GetExitPayment` | VPN, рынок и оплата выхода | — | нет | 0 | 0 |
| `GetProbeDomains` | VPN, рынок и оплата выхода | — | да | 0 | 0 |
| `GetRelayMarket` | VPN, рынок и оплата выхода | — | да | 2 | 0 |
| `GetSavedExits` | VPN, рынок и оплата выхода | — | нет | 0 | 0 |
| `GetSharingStatus` | VPN, рынок и оплата выхода | — | да | 5 | 0 |
| `GetSiteLists` | VPN, рынок и оплата выхода | — | да | 0 | 0 |
| `GetVPNAutoSwitch` | VPN, рынок и оплата выхода | — | нет | 0 | 0 |
| `GetVPNHistory` | VPN, рынок и оплата выхода | — | нет | 0 | 0 |
| `GetVPNStatus` | VPN, рынок и оплата выхода | — | да | 0 | 0 |
| `KillSwitchOn` | VPN, рынок и оплата выхода | — | нет | 0 | 0 |
| `ListExitNodes` | VPN, рынок и оплата выхода | — | да | 1 | 1 |
| `PayExit` | VPN, рынок и оплата выхода | — | да | 0 | 0 |
| `ProbeExitNode` | VPN, рынок и оплата выхода | — | да | 0 | 0 |
| `RefreshExitNodes` | VPN, рынок и оплата выхода | — | да | 2 | 0 |
| `SetAutoPay` | VPN, рынок и оплата выхода | — | нет | 0 | 0 |
| `SetCustomSites` | VPN, рынок и оплата выхода | — | да | 0 | 0 |
| `SetExitFavorite` | VPN, рынок и оплата выхода | — | нет | 0 | 0 |
| `SetExitFreePeers` | VPN, рынок и оплата выхода | — | да | 2 | 0 |
| `SetExitGatewayEnabled` | VPN, рынок и оплата выхода | — | да | 2 | 0 |
| `SetExitName` | VPN, рынок и оплата выхода | — | нет | 0 | 0 |
| `SetKillSwitch` | VPN, рынок и оплата выхода | — | нет | 2 | 0 |
| `SetPayAsset` | VPN, рынок и оплата выхода | — | нет | 0 | 0 |
| `SetProbeDomains` | VPN, рынок и оплата выхода | — | да | 0 | 0 |
| `SetVPNAutoSwitch` | VPN, рынок и оплата выхода | — | нет | 2 | 0 |
| `SetWholeComputer` | VPN, рынок и оплата выхода | — | да | 5 | 0 |
| `SharingNewLink` | VPN, рынок и оплата выхода | — | нет | 0 | 0 |
| `StartSharing` | VPN, рынок и оплата выхода | — | да | 3 | 0 |
| `StartVPN` | VPN, рынок и оплата выхода | — | да | 0 | 0 |
| `StartVPNAt` | VPN, рынок и оплата выхода | — | да | 0 | 0 |
| `StopSharing` | VPN, рынок и оплата выхода | — | да | 1 | 0 |
| `StopVPN` | VPN, рынок и оплата выхода | — | да | 0 | 0 |
| `StopVPNForSwitch` | VPN, рынок и оплата выхода | — | да | 0 | 0 |
| `WholeComputerSupported` | VPN, рынок и оплата выхода | — | нет | 0 | 0 |
| `ExportTonRecoveryPhrase` | кошелёк | — | нет | 1 | 0 |
| `GetOnRampURL` | кошелёк | — | нет | 2 | 0 |
| `GetSupport` | кошелёк | — | нет | 0 | 0 |
| `GetTonBalance` | кошелёк | — | нет | 0 | 0 |
| `GetTonHistory` | кошелёк | — | нет | 0 | 0 |
| `GetTonTopUpLink` | кошелёк | — | нет | 0 | 0 |
| `GetTonWallet` | кошелёк | — | нет | 0 | 0 |
| `GetVault` | кошелёк | — | нет | 0 | 0 |
| `GetVoucherEarnings` | кошелёк | — | нет | 1 | 0 |
| `OwnHTTPClient` | кошелёк | — | нет | 1 | 0 |
| `PayForTraffic` | кошелёк | — | нет | 0 | 0 |
| `SendTon` | кошелёк | — | нет | 0 | 0 |
| `SendUsdt` | кошелёк | — | нет | 0 | 0 |
| `SetSupportPercent` | кошелёк | — | нет | 0 | 0 |
| `VaultCancelWithdraw` | кошелёк | — | нет | 0 | 0 |
| `VaultDeposit` | кошелёк | — | нет | 0 | 0 |
| `VaultExecuteWithdraw` | кошелёк | — | нет | 0 | 0 |
| `VaultRequestWithdraw` | кошелёк | — | нет | 0 | 0 |

## Примечания

1. Методы `chat*`, `group*`, `file*` в этой ревизии сами не обращаются к `.node.*`: они идут
   через фасады (`convsFacade`, `groupsFacade`, `files`), которые держат `n.node`. Поэтому в
   колонке `.node.*` у них нули, но домен всё равно сетевой.
2. `ConnectionReport` (домен «логи и отчёты») читает состояние swarm, чтобы собрать отчёт,
   поэтому помечен как сетевой, хотя наружу отдаёт только текст.
3. Кошелёк (`ton*`, `vault*`, `support*`, `OwnHTTPClient`) и профиль (`Register`, `Login`,
   `Recover`, `VerifyPassword`, `ChangePassword`, `Remember*`, `GetSettings`, `SetSettings`,
   `GetMyID`, `GetMyPubKey`, `IsRegistered`, `TriggerPanicButton`) работают с хранилищем v1 и
   при `protocol: 2` продолжают работать. TON-запросы идут по HTTP, не через swarm v1.
   `StartNode`/`StopNode` — жизненный цикл, а не домен: они остаются на фасаде и при
   `protocol: 2` запускают режим без сети. В таблице они отнесены к профилю.
4. Обновлений в `NodeApi` нет: обновление десктопа живёт в `echofog-desktop-oss/app_update.go`.
5. `protocol` хранится в `ui_settings.json` профиля (`Protocol` в `persistedSettings`),
   по умолчанию в приложении 2 (`GetConfiguredConfig`; `config.DefaultConfig` для сервера v1 не менялся).
   `ECHOFOG_PROTOCOL=1` задаёт 1 для запуска, но сохранённое в профиле значение его перекрывает. `NodeApi.GetProtocol`/`SetProtocol` читают
   и сохраняют его; смена действует со следующего запуска.
6. Числа `.node.*` считаны по AST (селекторы `n.node.<поле>`), включая повторные обращения в
   одной строке. Сумма по экспортированным методам меньше общего числа по пакету: часть
   обращений стоит в неэкспортированных помощниках (334 методов всего).
7. Колонка «Бэкенд» — реализация, которой метод делегирует при `protocol: 1`: `v1NetBackend`
   (39 методов домена «сеть и доступ») и `v1ContactBackend` (13 методов домена «контакты»),
   перенесённые в T11.1b; `v1ChatBackend` (23), `v1GroupBackend` (39), `v1FileBackend` (12),
   перенесённые в T11.1c; `v1CallBackend` (38 методов домена «звонки и стримы»), перенесённый в
   T11.1d; `—` — метод пока остаётся на фасаде и проверяет режим сам. При `protocol: 2` на месте
   любого сетевого бэкенда стоит `v2PendingBackend`.

## T11.2: методы «сеть и доступ» и «контакты» при `protocol: 2`

`NodeApi.AttachV2(app)` подключает слой `internal/v2/app`: бэкенды сети и контактов становятся
`v2NetBackend`/`v2ContactBackend` (`backends_v2_net.go`). Остальные методы этих доменов отвечают
`ErrV2NotBuilt` через встроенный `v2PendingBackend`. Ошибки слоя `app` доходят до интерфейса русским
текстом в нейтральной форме (`app.UserMessage`), без внутренних строк.

Работают: `GetAccessStatus`, `SetAccessMode` (public/hidden; «isolated» — отказ), `ParseInvite`,
`JoinInvite`, `GetPeers` (без адресов), `GetNetworkStats`, `GetGuardStatus` (режим = класс сети
политики маршрута, `connected` = сессии через relay), `ListPasses`, `CreatePass` (приглашение скрытого
узла; ссылка отдаётся один раз), `ExtendPass`, `RevokePass`, `RemoveJoinedPeer`, `RotateAccessSecret`,
`ConnectionReport`; контакты: `GetContacts`, `SetContactProfile` (аватар пока не хранится),
`DeleteContact`, `BlockPeer`, `UnblockPeer`, `GetBlockedPeers`, `NewContact` (только по ссылке EchoFog в
`PubKey`: `AddByLink`, непустой `Alias` — имя контакта; `PeerID` не читается, node ID берётся из ссылки; один ключ
без ссылки — отказ «нужна ссылка»). Не сделаны: `ConnectToPeer`, `AddRelay`, bootstrap-методы, запросы на переписку,
`BanContact`.

## T9.4: домен «звонки и стримы» при `protocol: 2`

`NodeApi.AttachV2Calls(calls)` подключает `app.Calls` (`internal/v2/app/calls.go`): менеджер звонка v1
(деревья, слои, мост WebRTC в webview) над транспортом звонка поверх сессий v2. Бэкенд звонков
становится `v2CallBackend` (`backends_v2_call.go`); сам звонок (приглашение, комната, мост, состав, слоты, жалобы,
фон) — общий с телефоном `v2api.CallBackend` (`pkg/api/v2api/calls.go`), фасад добавляет экран, группы и путь. Работают: вход и выход (`JoinCall` отдаёт SDP-offer
моста, `SubmitCallAnswer`, `LeaveCall`), состав и слоты, стримы (`StartStream`, `StartScreenShare`,
`WatchStream`, качество, статистика), голос (`SetVADState`), фон плитки, жалобы, `SetCaptureEncoder`,
`PublishCaptureRTP` и `CaptureRTPBudget` — через них десктоп ведёт нативный захват (`nativecap`) без
правок. Работают и путь с релеями: `GetCallPath` (`app.Calls.Path`, маршрут из `network.call_route` и
состояние связи с каждым участником) и `GetCallRelays` (подключённые сессии с флагом релея). Не сделана
(остаётся `ErrV2NotBuilt`): `SwitchCallRelay` — выбор релея это следующая часть. Медиа принимается только
от участников комнаты, в которой находится узел (`Runtime.SetCallAdmit` из состава комнаты, кэш 100 мс).

## T11.3d: домены «чаты», «группы и каналы», «файлы» при `protocol: 2`

`NodeApi.AttachV2Messenger(app)` (после `AttachV2`) подставляет `v2MsgBackend` (`backends_v2_chat.go`, `_group.go`, `_file.go`) на
место `chat`, `group` и `file`. DTO — те же, что у v1 (`ChatMessage`, `ConversationDTO`, `ConvChange`, `GroupDTO`, `GroupMemberDTO`,
`GroupInviteDTO`, `GroupRoleDTO`, `ChannelDTO`, `GroupEvent`, `dto.FileTransferDTO`); события десктоп отдаёт прежними именами:
`conv:change` (`SubscribeConversations`), `group:event` (`SubscribeGroupEvents`), `file:transfer` (`OnFileTransfer`), `message:state`
(`OnMessageState`: новое состояние своего сообщения — `offline`, `relayed`, `delivered`, `read`, `expired`). `new_message` в v2
молчит (новое сообщение приходит в `conv:change`). Подписки, сделанные до `AttachV2Messenger`,
запоминаются и повторяются при подключении; новая подписка заменяет прежнюю (`SubscribeConversations`, `SubscribeGroupEvents`).

- **Имена людей.** Сообщение называет автора peer ID v1 (хеш ключа), а контакты и участники — node ID. Бэкенд переводит `Author`,
  `DeletedBy`, `PinnedBy`, `Mentions`, `Reactions[].By`, журнал модерации в node ID (`app.NodeOfPeer`); неизвестный остаётся как есть.
- **Виды групп:** v1 `group`/`channel`/`swarm` ↔ app `private`/`channel`/`open`.
- **Работают:** все методы чатов (кроме сохранённых и `ResetEncryptionSession`), каналы/категории/треды, роли, приглашения и заявки,
  модерация, файлы (отправка, приём, группа), `GetMessages`, `SendMessage`, `GetGroupMessages`, `SendGroupMessage`.
- **ErrV2NotBuilt:** `ResetEncryptionSession`, `DeleteGroup` (удалить для всех); сохранённые, `AddGroupMember` и снимок — в T11.3e-2.
- **Новые методы фасада (T7.7), только при v2:** `ChatNotify`/`SetChatNotify` (`all|mentions|none`, на устройстве), `ChatFollow`/
  `ChatFollowing` (подписка на тред), `GroupVoice` (`VoiceMemberDTO`, состав голосовой комнаты). При `protocol: 1` — `ErrV2NotBuilt`.
- **Не передаётся по сети:** канал и тред файла группы (в предложении файла нет такого поля) — только в ответе вызова.

## T11.4: звонки групп, приглашение в звонок и бесплатный VPN при `protocol: 2`

- **Звонки групп и комнат** (`AttachV2GroupCalls(app)` после `AttachV2Calls`): `StartGroupCall`, `StartRoomCall`, `ActiveGroupCall`,
  `KeepGroupCallAlive`, `KeepRoomCallAlive`, `EndGroupCall`, `EndRoomCall`, `LeaveRoomCall`; `ChannelDTO.Call` у голосовой комнаты.
  Событие `group:event` получило виды `call` (звонит; только своя группа), `callactive` (звонок уже идёт; комната не звонит) и
  `callend` с полями `callId`, `coordinator`, `room`. Состав звонка не в журнале: участники раз в 45 с повторяют анонс по chat/2
  (сообщение с метаданными `fogcall2:` + JSON `{v,k,g,r,c,o}`, видов `call|alive|end|leave`); звонок без анонса 150 с закончен.
  Анонс принимается только от участника группы с правом голоса (и в комнате — по её правам), координатор должен быть участником;
  остальное молчание. Анонсы заблокированного контакта отбрасываются.
  Эфемерные события звонка (бросок `throw`, переключатели комнаты `tcfg`/`rcfg`, поле `s` в `alive`) идут тем же каналом и описаны в
  `docs/protocol/v2/call-events.md` (реестр: тип, размер, частота у получателя, кто может, переключатель, «никогда в журнал»); в `group:event`
  это виды `callthrow` (`throw`, `target`) и `callcfg` (`throws` и `switches`: имя → вкл/выкл).
- **`InviteToCall`**: сообщение личного чата `fogcall://<секрет>/<координатор>` (формат v1, чат показывает его как звонок).
- **VPN без оплаты** (`AttachV2VPN(app)` после `AttachV2`): `StartVPNVia(ссылка выхода)`, `StartVPN(node)`, `StopVPN`, `StopVPNForSwitch`,
  `ConnectLastExit`, `GetVPNStatus`, `GetSavedExits`, `ListExitNodes` (сохранённые), `SetExitName`, `SetExitFavorite`, `ForgetExit`,
  `GetVPNHistory`, `ClearVPNHistory`. Локальный SOCKS5 через exit/2; все выходы бесплатные (`PriceKnown: true`, цена 0).
  Причины отказа T10.4 идут в `VPNStatus.LastRefusalReason` и `VPNSession.RefusedBy` кодами `no-camouflage`, `unreachable`, `busy`,
  `policy`, `rate-limited`, `no-path`; `VPNStatus.ExitState`: `checking`, `ok`, `unreachable` (нет пути), `no-camouflage`.
  Остаются `ErrV2NotBuilt`: оплата, рынок, пробы, режим всего компьютера, автопереключение, `StartVPNAt`,
  `SwitchCallRelay` (выбор релея — следующая часть; путь и список релеев настоящие, см. T9.4).

## T11.3e-2: остаток паритета чата при `protocol: 2` (провод не менялся)

Всё ниже работает в `app` и на фасаде `AttachV2Messenger`; по сети уходит только то, что и так уходит (события журнала, личное сообщение).

- **Сохранённые сообщения** (`ListSavedMessages`, `SaveMessage`, `UnsaveMessage`): только на этом устройстве, в хранилище `app` (префикс `sv/`),
  ни письма в сеть, ни события в журнал. Предел 5000 записей (`app.MaxSaved`), текст режется по руне на 64 КиБ. Узел отправителя — как в сообщении.
- **`AddGroupMember(groupID, ключ)`** — личное приглашение контакту сообщением в его чат (обычное приглашение группы, 1 использование, неделя).
  Аргумент — node ID или ключ аккаунта. Участником он становится только после `JoinGroup`; в составе до ответа ничего не меняется.
  Отказы: нет такого контакта, заблокирован, уже в группе (`ErrAlreadyMember`), нет права приглашать. Экран пишет «Приглашение отправлено».
- **Снимок группы** (`GroupSnapshotExport`/`GroupSnapshotImport`): файл `.fogzip`, внутри gzip(JSON) с приглашением и
  подписанными событиями журнала; XChaCha20-Poly1305. Две версии формата: `FOGZIP3` — **без пароля** (пустой пароль и
  есть признак этой версии; ключ — `CanonicalHash` генезиса группы, он лежит в файле открытым, поэтому такой файл
  откроет любой, у кого он есть), `FOGZIP2` — с паролем (Argon2id 3/64 MiB/4, соль в файле). Пароль необязателен,
  минимума длины и правил сложности нет: годится и один символ; непустой пароль на `FOGZIP3` тоже открывает файл.
  Импорт входит по приглашению и принимает каждое событие как при sync; изменённое событие и событие чужой группы
  отбрасываются. Файл v1 (`FOGZIP1`) не принимается: `ErrSnapshotVersion` («создано другой версией»); битый файл и
  неверный пароль дают один отказ `ErrSnapshotFile`. Выгрузка делает приглашение на неделю, 10 использований (нужно
  право приглашать); если приглашений уже на потолке, берётся быстрая ссылка группы.
- **`ChatDraftPut(draft)` / `ChatDrafts()`**: черновики только на этом устройстве, в хранилище `app` (префикс `dr/`, зашифровано ключом
  профиля); в журнал и синхронизацию не попадают; уходят вместе с чатом. Только протокол 2.
- **`SetChatMutedUntil(ref, unixSec)` / `ChatMutedUntil(ref)`**: отключение звука на срок, локально; срок не больше года, 0 или прошедшее время снимает.
  Работает как режим «ничего»: упоминание остаётся громким. В `ConversationDTO.mutedUntil` — для строки списка.
- **Непрочитанные и последнее по каналам:** `ChannelDTO.unread`, `.mentions`, `.lastTs`, `.last` (последнее сообщение канала) — из журнала и
  собственных отметок прочтения; для главного канала — `ChatMainChannel`. Своё сообщение читает канал.
- **`GroupInviteDTO.webLink`** и `InviteSpec.Web`: `https://<страница входа>/join/#group/<данные>` (у `:3` данные с префиксом `v3_`) (данные во фрагменте; хост — `app.Config.JoinHost`,
  пусто — нет ссылки). `InspectGroupInvite` и `JoinGroup` принимают и такую форму. Страница сайта должна разбирать `#group/…` (отдельной веткой).
- **`group:event` `message`** идёт только для нового сообщения (`app.ConvChange.Fresh`): правка, удаление, реакция, закреп и ответ на старое
  сообщение приходят в `conv:change`, без уведомления и без роста непрочитанных. Свой выход из группы не даёт `removed`.
- **Ждут провода (SPEC-FIX-1108, T11.3e-1):** файл в группе и `DeleteGroup` — остаются `ErrV2NotBuilt`/прежним поведением; формат не придуман.

## E29-ALBUM-1: альбомы (только `protocol: 2`)

- **`SendAlbum(pubKey, paths, caption)`** и **`SendGroupAlbum(groupID, channel, thread, paths, caption)`**: 2–10 фото или видео с одной
  подписью (docs/protocol/v2/album.md). При `protocol: 1` — отказ.

## T11.3e-1: файл в группе и закрытие группы при `protocol: 2`

- **`SendGroupFile(groupID, channel, thread, path)`**: файл в группе — вложение (`att`) события `message` журнала группы; канал и тред — поля
  события. Личных предложений участникам нет (`fileOffers` = 0). Байты — по files/2 от автора. Нужно право слать файлы в канал
  (`MayPost`), иначе `ErrNoRight`; в закрытой группе — `ErrGroupClosed`. Карточка файла (`ChatMessage.file`: `id` = fid, `name`, `size`,
  `mime`, `root`) приходит всем участникам вместе с событием, в том числе офлайн-участникам после sync; у получателя появляется входящая передача
  (`file:transfer`, `Group`, `Channel`, `Thread` из события), скачивание — `AcceptFile(fid)`.
- **Правило получателя (services §8):** предложение files/2 от неконтакта принимается, только если в журнале общей группы есть событие с этим fid,
  автор события — отправитель, корень и размер совпадают, автор в беседе и вправе писать файл в этот канал. Иначе тихий отказ. Контакт по-прежнему
  может предложить файл лично.
- **Отдача байтов:** `files.Share.Authorize` решает при каждом WANT: запрашивающий — участник беседы, в журнале которой есть сообщение с этим fid.
  Удалённый из группы или удалённое сообщение — отказ (CANCEL 3, как для неизвестного файла).
- **`DeleteGroup(groupID)`** = закрыть группу (`group.close`): только владелец, необратимо, повтор ничего не меняет. Событие несёт вектор «последний seq
  каждого автора»; всё сверх вектора отвергается (в том числе у тех, кто принял раньше: журнал пересобирается). Участники получают
  `group:event` `removed` с `reason: "deleted"` (владелец, закрывший группу, — нет). `GroupDTO.closed` и `readOnly` у закрытой; права группы только чтение;
  `ChatSend` и прочие записи — `ErrGroupClosed`; вход и приглашения отклоняются молча. «Удалить у себя» — `LeaveGroup`/`ForgetGroup`, локально.
  Копии у участников сами не исчезают (текст в диалоге изменён).
- **Снимок `.fogzip`** несёт вложения и `group.close` как обычные события журнала; снимок закрытой группы не делается (`ErrGroupClosed`).
- Файл в группе у держателей, не авторов (раздача с нескольких узлов), не сделан: отдаёт автор.

## CALLS-DESKTOP-1 шаг 0: честный интерфейс v2

Тест-сторож `backends_v2_pending_guard_test.go` собирает по AST методы `v2PendingBackend`, вычитает
переопределения любого бэкенда с приёмником `v2*` (не только файлов `backends_v2_*.go`: `v2_bootstrap.go`
и `v2_*.go` тоже переопределяют заглушки), собирает `App.<Метод>(` в `echofog-desktop-oss/frontend/src`
по файлам (кроме `lib/dev/mock.js`) и падает на каждом месте вызова, у которого нет записи в
`v2PendingCallsAllowed`. Запись привязана к методу **и файлу** и несёт три поля: причина, файл
фронтенд-теста и имя случая в нём. Сторож не верит причине на слово — случай обязан её доказывать:

- `метод скрыт` — элемент за проверкой протокола, на protocol 2 скрыт или неактивен; тест проверяет,
  что действие не запускается (`v1only(`, `!v1`, `!v2`, `$showPaid`, `disabled=`);
- `путь v1` — экран на protocol 2 не монтируется; тест проверяет условие монтирования (`!v2`, `$showPaid`).

Вида «БЛОК» больше нет: экран, смонтированный на protocol 2, обязан загейтить или скрыть действие в
этой ветке, а не записывать пробел.

Устаревшая запись (метода больше нет в заглушках, места вызова нет, теста или случая нет, случай не
называет метод) валит тест. Причины для методов, которые отвечают нулём без ошибки (`GetSharingStatus`,
`GetExitPayment`), — про честное состояние экрана, а не про текст ошибки.

Остаток после V2-FIELD-1 и исправления 1:

- **Звонки:** `SwitchCallRelay` и `AddRelay` в панели пути остаются на protocol 1, на v2 — строка
  «выбор релея появится в следующей части»; `MeasureUploadCapacity` в звонках (кнопка «Измерить»
  неактивна). `GetCallPath` и `GetCallRelays` на v2 настоящие (T9.4): значок пути и панель показывают
  прямой/релейный путь каждого участника и подключённые релеи. Настоящие и не отключаются: 1:1,
  группы, комнаты, ростер, слоты, стримы, качества, `SetCallBackdrop`.
- **Сеть и защита:** `SetGuardMode`, `PinGuard`, `UnpinGuard` (карточка защиты неактивна, пока протокол
  не известен как 1), `RefreshExitNodes` (поиск выходов v1 не запускается на protocol 2); `GetGuardStatus`
  работает. Карточка узлов входа — это и есть список v2 (`v2_bootstrap.go`), она остаётся.
- **Общий экран VPN:** раздача и рынок v1 (`GetSharingStatus`, `StartSharing`, `StopSharing`,
  `GetExitPayment`, `PayExit`, `ProbeExitNode`, `SetPayAsset`, `SetAutoPay`, `SetVPNAutoSwitch`,
  `SetExitFreePeers`) на protocol 2 не вызываются, их элементы скрыты или неактивны с подсказкой;
  «Поделиться» неактивна, `RelayCard` и `SiteCheck` не монтируются.
- **Пути v1, ждут своих экранов v2:** релеи (`GetRelayStatus`, `SetRelaySettings`, `AddRelay` в
  `RelayCard`), проверка сайтов (`CheckSites`, `GetSiteLists`, `GetProbeDomains`, `SetProbeDomains`,
  `SetCustomSites`), запросы на переписку (`AcceptMessageRequest`, `DismissMessageRequest`; ветка
  «заблокирован» у `RequestBar` работает на обоих протоколах).
- **Окно ссылок:** `AddRelay` в `OpenLink.svelte` на protocol 2 не рисуется — вместо кнопки
  нейтральная строка «релеи на этой сети пока недоступны», а устаревший клик не доходит до ядра;
  `StartVPNVia` и `AddBootstrapNode` в этом окне настоящие на v2.

## MSG-FUN-2: стена пикселей пространства при `protocol: 2`

Спека: `docs/protocol/v2/pixelwall.md`. Стена — записи журнала группы вида `pixel` (11), не сообщения: в ленту, поиск, непрочитанные и «последнее
сообщение» не попадают. Состояние — функция множества записей (последний писавший по `(lamport, id)`, лимит частоты по `ts` автора и по `seq`),
одинаково у всех при любом порядке доставки; лимит проверяет каждый получатель по своему журналу.

- Методы `NodeApi` (только при v2, иначе `ErrV2NotBuilt`): `PixelWall(groupID)` (`PixelWallDTO`: размеры, `cells` base64, `counted`, `nextAt`, `canPlace`,
  `canSetup`, `closed`), `PixelPlace(groupID, x, y, color)`, `PixelSetup(groupID, enabled, width, height, intervalSecs)` (право управлять каналами),
  `PixelHistory(groupID, from, limit)` (таймлапс, страницы до 5000), `PixelExport(groupID, scale, path)` (PNG, масштаб 1..16).
- Событие `group:event` вида `pixel` (`groupId`): стену нужно перерисовать. Закрытая группа не принимает пикселей и настроек; стена остаётся архивом.
- Ошибки: `ErrPixelWait` (ждите; `nextAt` говорит когда), `ErrPixelOff`, `ErrPixelBad`, `ErrNoRight`, `ErrGroupClosed` — в `app.UserMessage`.
- Часы журнала: `convsync.Config.Now` теперь ставит и часы `convlog` (`Log.SetClock`): время событий идёт по часам узла (AD13); часы получателя пиксель не судят (спека §4.1: модель времени и обход — свидетели из журнала).
