export namespace contacts {
	
	export class Blocked {
	    peer_id: string;
	    alias?: string;
	    at: number;
	
	    static createFrom(source: any = {}) {
	        return new Blocked(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.peer_id = source["peer_id"];
	        this.alias = source["alias"];
	        this.at = source["at"];
	    }
	}
	export class Request {
	    peer_id: string;
	    pub_key?: string;
	    first: number;
	    last: number;
	    count: number;
	
	    static createFrom(source: any = {}) {
	        return new Request(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.peer_id = source["peer_id"];
	        this.pub_key = source["pub_key"];
	        this.first = source["first"];
	        this.last = source["last"];
	        this.count = source["count"];
	    }
	}

}

export namespace convlog {
	
	export class FileRef {
	    id: string;
	    name: string;
	    size: number;
	    root?: string;
	    mime?: string;
	    thumb?: string;
	    w?: number;
	    h?: number;
	
	    static createFrom(source: any = {}) {
	        return new FileRef(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.size = source["size"];
	        this.root = source["root"];
	        this.mime = source["mime"];
	        this.thumb = source["thumb"];
	        this.w = source["w"];
	        this.h = source["h"];
	    }
	}
	export class MsgCan {
	    edit: boolean;
	    delete: boolean;
	    pin: boolean;
	    react: boolean;
	    reply: boolean;
	
	    static createFrom(source: any = {}) {
	        return new MsgCan(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.edit = source["edit"];
	        this.delete = source["delete"];
	        this.pin = source["pin"];
	        this.react = source["react"];
	        this.reply = source["reply"];
	    }
	}
	export class Reaction {
	    emoji: string;
	    count: number;
	    by: string[];
	    mine: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Reaction(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.emoji = source["emoji"];
	        this.count = source["count"];
	        this.by = source["by"];
	        this.mine = source["mine"];
	    }
	}
	export class Message {
	    id: string;
	    conv: string;
	    author: string;
	    mine: boolean;
	    ts: number;
	    lamport: number;
	    type: number;
	    text: string;
	    metadata?: string;
	    replyTo?: string;
	    thread?: string;
	    channel?: string;
	    edited: boolean;
	    editedAt?: number;
	    deleted: boolean;
	    deletedBy?: string;
	    withheld?: boolean;
	    silent?: boolean;
	    pinned: boolean;
	    pinnedBy?: string;
	    pinnedAt?: number;
	    reactions: Reaction[];
	    replies: number;
	    lastReplyAt?: number;
	    threadTitle?: string;
	    legacy?: boolean;
	    mentions?: string[];
	    mentionsAll?: boolean;
	    mentioned?: boolean;
	    state?: string;
	    kind: string;
	    file?: FileRef;
	    can: MsgCan;
	
	    static createFrom(source: any = {}) {
	        return new Message(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.conv = source["conv"];
	        this.author = source["author"];
	        this.mine = source["mine"];
	        this.ts = source["ts"];
	        this.lamport = source["lamport"];
	        this.type = source["type"];
	        this.text = source["text"];
	        this.metadata = source["metadata"];
	        this.replyTo = source["replyTo"];
	        this.thread = source["thread"];
	        this.channel = source["channel"];
	        this.edited = source["edited"];
	        this.editedAt = source["editedAt"];
	        this.deleted = source["deleted"];
	        this.deletedBy = source["deletedBy"];
	        this.withheld = source["withheld"];
	        this.silent = source["silent"];
	        this.pinned = source["pinned"];
	        this.pinnedBy = source["pinnedBy"];
	        this.pinnedAt = source["pinnedAt"];
	        this.reactions = this.convertValues(source["reactions"], Reaction);
	        this.replies = source["replies"];
	        this.lastReplyAt = source["lastReplyAt"];
	        this.threadTitle = source["threadTitle"];
	        this.legacy = source["legacy"];
	        this.mentions = source["mentions"];
	        this.mentionsAll = source["mentionsAll"];
	        this.mentioned = source["mentioned"];
	        this.state = source["state"];
	        this.kind = source["kind"];
	        this.file = this.convertValues(source["file"], FileRef);
	        this.can = this.convertValues(source["can"], MsgCan);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class ModEntry {
	    ts: number;
	    actor: string;
	    action: string;
	    target?: string;
	    role?: string;
	    detail?: string;
	    until?: number;
	    message?: string;
	    channel?: string;
	
	    static createFrom(source: any = {}) {
	        return new ModEntry(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ts = source["ts"];
	        this.actor = source["actor"];
	        this.action = source["action"];
	        this.target = source["target"];
	        this.role = source["role"];
	        this.detail = source["detail"];
	        this.until = source["until"];
	        this.message = source["message"];
	        this.channel = source["channel"];
	    }
	}
	
	export class Override {
	    role: string;
	    allow?: number;
	    deny?: number;
	
	    static createFrom(source: any = {}) {
	        return new Override(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.role = source["role"];
	        this.allow = source["allow"];
	        this.deny = source["deny"];
	    }
	}

}

export namespace dto {
	
	export class CallMediaSlotDTO {
	    slot: string;
	    kind: string;
	    peer: string;
	    streamId: string;
	    active: boolean;
	
	    static createFrom(source: any = {}) {
	        return new CallMediaSlotDTO(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.slot = source["slot"];
	        this.kind = source["kind"];
	        this.peer = source["peer"];
	        this.streamId = source["streamId"];
	        this.active = source["active"];
	    }
	}
	export class CallRosterDTO {
	    callId: string;
	    self: string;
	    coordinator: string;
	    members: string[];
	    streams: string[];
	    backdrops?: Record<string, string>;
	
	    static createFrom(source: any = {}) {
	        return new CallRosterDTO(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.callId = source["callId"];
	        this.self = source["self"];
	        this.coordinator = source["coordinator"];
	        this.members = source["members"];
	        this.streams = source["streams"];
	        this.backdrops = source["backdrops"];
	    }
	}
	export class ContactDTO {
	    peer_id: string;
	    pub_key: string;
	    alias: string;
	    avatar_base64: string;
	    is_online: boolean;
	    last_seen: number;
	
	    static createFrom(source: any = {}) {
	        return new ContactDTO(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.peer_id = source["peer_id"];
	        this.pub_key = source["pub_key"];
	        this.alias = source["alias"];
	        this.avatar_base64 = source["avatar_base64"];
	        this.is_online = source["is_online"];
	        this.last_seen = source["last_seen"];
	    }
	}
	export class SafetyDTO {
	    code: string;
	    verified: boolean;
	
	    static createFrom(source: any = {}) {
	        return new SafetyDTO(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.code = source["code"];
	        this.verified = source["verified"];
	    }
	}
	export class DraftDTO {
	    key: string;
	    text: string;
	    replyId?: string;
	    replySender?: string;
	    replyMine?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new DraftDTO(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.key = source["key"];
	        this.text = source["text"];
	        this.replyId = source["replyId"];
	        this.replySender = source["replySender"];
	        this.replyMine = source["replyMine"];
	    }
	}
	export class FileTransferDTO {
	    id: string;
	    peer: string;
	    dir: string;
	    name: string;
	    size: number;
	    mime?: string;
	    state: string;
	    error?: string;
	    path?: string;
	    done: number;
	    rate: number;
	    stalled: boolean;
	    group?: string;
	    members?: number;
	    delivered?: number;
	    fetching?: number;
	    pinned?: boolean;
	    cleared?: boolean;
	    voiceNote?: boolean;
	    created: number;
	    updated: number;
	
	    static createFrom(source: any = {}) {
	        return new FileTransferDTO(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.peer = source["peer"];
	        this.dir = source["dir"];
	        this.name = source["name"];
	        this.size = source["size"];
	        this.mime = source["mime"];
	        this.state = source["state"];
	        this.error = source["error"];
	        this.path = source["path"];
	        this.done = source["done"];
	        this.rate = source["rate"];
	        this.stalled = source["stalled"];
	        this.group = source["group"];
	        this.members = source["members"];
	        this.delivered = source["delivered"];
	        this.fetching = source["fetching"];
	        this.pinned = source["pinned"];
	        this.cleared = source["cleared"];
	        this.voiceNote = source["voiceNote"];
	        this.created = source["created"];
	        this.updated = source["updated"];
	    }
	}
	export class CacheClearedDTO {
	    files: number;
	    bytes: number;
	
	    static createFrom(source: any = {}) {
	        return new CacheClearedDTO(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.files = source["files"];
	        this.bytes = source["bytes"];
	    }
	}
	export class StorageChatDTO {
	    chatId: string;
	    bytes: number;
	    files: number;
	
	    static createFrom(source: any = {}) {
	        return new StorageChatDTO(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.chatId = source["chatId"];
	        this.bytes = source["bytes"];
	        this.files = source["files"];
	    }
	}
	export class StorageUsageDTO {
	    history: number;
	    media: number;
	    voice: number;
	    logs: number;
	    db: number;
	    total: number;
	    mediaFiles: number;
	    chats: StorageChatDTO[];
	    downloadDir: string;
	    mediaLimit: number;
	    autoDownloadMax: number;
	    voiceAutoDownload: boolean;
	
	    static createFrom(source: any = {}) {
	        return new StorageUsageDTO(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.history = source["history"];
	        this.media = source["media"];
	        this.voice = source["voice"];
	        this.logs = source["logs"];
	        this.db = source["db"];
	        this.total = source["total"];
	        this.mediaFiles = source["mediaFiles"];
	        this.chats = this.convertValues(source["chats"], StorageChatDTO);
	        this.downloadDir = source["downloadDir"];
	        this.mediaLimit = source["mediaLimit"];
	        this.autoDownloadMax = source["autoDownloadMax"];
	        this.voiceAutoDownload = source["voiceAutoDownload"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class MessageDTO {
	    id: string;
	    is_mine: boolean;
	    sender_id: string;
	    target_id: string;
	    target_pub_key?: string;
	    type: number;
	    text?: string;
	    content_hash?: string;
	    metadata?: string;
	    timestamp: number;
	    reply_to_id?: string;
	    app_id?: string;
	    pending?: boolean;
	    state?: string;
	    request?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new MessageDTO(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.is_mine = source["is_mine"];
	        this.sender_id = source["sender_id"];
	        this.target_id = source["target_id"];
	        this.target_pub_key = source["target_pub_key"];
	        this.type = source["type"];
	        this.text = source["text"];
	        this.content_hash = source["content_hash"];
	        this.metadata = source["metadata"];
	        this.timestamp = source["timestamp"];
	        this.reply_to_id = source["reply_to_id"];
	        this.app_id = source["app_id"];
	        this.pending = source["pending"];
	        this.state = source["state"];
	        this.request = source["request"];
	    }
	}
	export class SavedMessageDTO {
	    id: string;
	    chatId: string;
	    chatName: string;
	    msgId: string;
	    channel?: string;
	    thread?: string;
	    sender?: string;
	    mine: boolean;
	    text: string;
	    fileName?: string;
	    fileSize?: number;
	    ts: number;
	    savedAt: number;
	
	    static createFrom(source: any = {}) {
	        return new SavedMessageDTO(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.chatId = source["chatId"];
	        this.chatName = source["chatName"];
	        this.msgId = source["msgId"];
	        this.channel = source["channel"];
	        this.thread = source["thread"];
	        this.sender = source["sender"];
	        this.mine = source["mine"];
	        this.text = source["text"];
	        this.fileName = source["fileName"];
	        this.fileSize = source["fileSize"];
	        this.ts = source["ts"];
	        this.savedAt = source["savedAt"];
	    }
	}
	export class StreamQualityDTO {
	    id: string;
	    label: string;
	    width: number;
	    height: number;
	    fps: number;
	    bitrateKbps: number;
	    codec: string;
	    fits: boolean;
	
	    static createFrom(source: any = {}) {
	        return new StreamQualityDTO(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.label = source["label"];
	        this.width = source["width"];
	        this.height = source["height"];
	        this.fps = source["fps"];
	        this.bitrateKbps = source["bitrateKbps"];
	        this.codec = source["codec"];
	        this.fits = source["fits"];
	    }
	}
	export class SupportDTO {
	    available: boolean;
	    percent: number;
	    pendingTon: string;
	    pendingUsdt: string;
	    address: string;
	
	    static createFrom(source: any = {}) {
	        return new SupportDTO(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.available = source["available"];
	        this.percent = source["percent"];
	        this.pendingTon = source["pendingTon"];
	        this.pendingUsdt = source["pendingUsdt"];
	        this.address = source["address"];
	    }
	}
	export class TonBalanceDTO {
	    nano: string;
	    ton: string;
	    deployed: boolean;
	    usdRate: number;
	    usdtAvailable: boolean;
	    usdt: string;
	
	    static createFrom(source: any = {}) {
	        return new TonBalanceDTO(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.nano = source["nano"];
	        this.ton = source["ton"];
	        this.deployed = source["deployed"];
	        this.usdRate = source["usdRate"];
	        this.usdtAvailable = source["usdtAvailable"];
	        this.usdt = source["usdt"];
	    }
	}
	export class TonTxDTO {
	    asset: string;
	    hash: string;
	    time: number;
	    incoming: boolean;
	    ton: string;
	    counterparty: string;
	    comment: string;
	    feeTon: string;
	    failed: boolean;
	
	    static createFrom(source: any = {}) {
	        return new TonTxDTO(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.asset = source["asset"];
	        this.hash = source["hash"];
	        this.time = source["time"];
	        this.incoming = source["incoming"];
	        this.ton = source["ton"];
	        this.counterparty = source["counterparty"];
	        this.comment = source["comment"];
	        this.feeTon = source["feeTon"];
	        this.failed = source["failed"];
	    }
	}
	export class TonWalletDTO {
	    address: string;
	    rawAddress: string;
	    network: string;
	    topUpLink: string;
	    frozen: boolean;
	
	    static createFrom(source: any = {}) {
	        return new TonWalletDTO(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.address = source["address"];
	        this.rawAddress = source["rawAddress"];
	        this.network = source["network"];
	        this.topUpLink = source["topUpLink"];
	        this.frozen = source["frozen"];
	    }
	}
	export class VaultDTO {
	    address: string;
	    deployed: boolean;
	    depositTon: string;
	    closing: boolean;
	    withdrawAt: number;
	    canFinish: boolean;
	    minFirstTon: string;
	
	    static createFrom(source: any = {}) {
	        return new VaultDTO(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.address = source["address"];
	        this.deployed = source["deployed"];
	        this.depositTon = source["depositTon"];
	        this.closing = source["closing"];
	        this.withdrawAt = source["withdrawAt"];
	        this.canFinish = source["canFinish"];
	        this.minFirstTon = source["minFirstTon"];
	    }
	}
	export class VoucherEarningsDTO {
	    owedTon: string;
	    cashedTon: string;
	    quoteNano: number;
	    claimProblem?: string;
	    walletAddr?: string;
	
	    static createFrom(source: any = {}) {
	        return new VoucherEarningsDTO(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.owedTon = source["owedTon"];
	        this.cashedTon = source["cashedTon"];
	        this.quoteNano = source["quoteNano"];
	        this.claimProblem = source["claimProblem"];
	        this.walletAddr = source["walletAddr"];
	    }
	}

}

export namespace logging {
	
	export class Entry {
	    // Go type: time
	    time: any;
	    level: string;
	    message: string;
	    attrs?: Record<string, string>;
	
	    static createFrom(source: any = {}) {
	        return new Entry(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.time = this.convertValues(source["time"], null);
	        this.level = source["level"];
	        this.message = source["message"];
	        this.attrs = source["attrs"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

export namespace main {
	
	export class LinkGuestDTO {
	    code: string;
	    done: boolean;
	    copy?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new LinkGuestDTO(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.code = source["code"];
	        this.done = source["done"];
	        this.copy = source["copy"];
	    }
	}
	
	export class AutoUnlockDTO {
	    profile: string;
	    unlocked: boolean;
	    reason: string;
	    error: string;
	
	    static createFrom(source: any = {}) {
	        return new AutoUnlockDTO(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.profile = source["profile"];
	        this.unlocked = source["unlocked"];
	        this.reason = source["reason"];
	        this.error = source["error"];
	    }
	}
	export class AutostartDTO {
	    supported: boolean;
	    enabled: boolean;
	    program: string;
	    blocked: boolean;
	
	    static createFrom(source: any = {}) {
	        return new AutostartDTO(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.supported = source["supported"];
	        this.enabled = source["enabled"];
	        this.program = source["program"];
	        this.blocked = source["blocked"];
	    }
	}
	export class CrashReport {
	    reason: string;
	    where: string;
	    text: string;
	    version: string;
	    os: string;
	
	    static createFrom(source: any = {}) {
	        return new CrashReport(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.reason = source["reason"];
	        this.where = source["where"];
	        this.text = source["text"];
	        this.version = source["version"];
	        this.os = source["os"];
	    }
	}
	export class Features {
	    vpn: boolean;
	    wallet: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Features(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.vpn = source["vpn"];
	        this.wallet = source["wallet"];
	    }
	}
	export class NativeScreenInfo {
	    available: boolean;
	    reason?: string;
	
	    static createFrom(source: any = {}) {
	        return new NativeScreenInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.available = source["available"];
	        this.reason = source["reason"];
	    }
	}
	export class NativeScreenStatsDTO {
	    active: boolean;
	    streamId: string;
	    at: number;
	    captured: number;
	    encoded: number;
	    sent: number;
	    skipped: number;
	    keyframes: number;
	    bytes: number;
	    packets: number;
	    encodeSeconds: number;
	    width: number;
	    height: number;
	    fps: number;
	    lowered?: string;
	    sourceWidth: number;
	    sourceHeight: number;
	    bitrateKbps: number;
	    encoder: string;
	    adapter: string;
	    hardware: boolean;
	    temporalLayers?: number;
	    pacerDelayMs: number;
	
	    static createFrom(source: any = {}) {
	        return new NativeScreenStatsDTO(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.active = source["active"];
	        this.streamId = source["streamId"];
	        this.at = source["at"];
	        this.captured = source["captured"];
	        this.encoded = source["encoded"];
	        this.sent = source["sent"];
	        this.skipped = source["skipped"];
	        this.keyframes = source["keyframes"];
	        this.bytes = source["bytes"];
	        this.packets = source["packets"];
	        this.encodeSeconds = source["encodeSeconds"];
	        this.width = source["width"];
	        this.height = source["height"];
	        this.fps = source["fps"];
	        this.lowered = source["lowered"];
	        this.sourceWidth = source["sourceWidth"];
	        this.sourceHeight = source["sourceHeight"];
	        this.bitrateKbps = source["bitrateKbps"];
	        this.encoder = source["encoder"];
	        this.adapter = source["adapter"];
	        this.hardware = source["hardware"];
	        this.temporalLayers = source["temporalLayers"];
	        this.pacerDelayMs = source["pacerDelayMs"];
	    }
	}
	export class PickedFile {
	    token: string;
	    name: string;
	    size: number;
	
	    static createFrom(source: any = {}) {
	        return new PickedFile(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.token = source["token"];
	        this.name = source["name"];
	        this.size = source["size"];
	    }
	}
	export class ProtocolDTO {
	    running: number;
	    next: number;
	
	    static createFrom(source: any = {}) {
	        return new ProtocolDTO(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.running = source["running"];
	        this.next = source["next"];
	    }
	}
	export class RememberedUnlockDTO {
	    supported: boolean;
	    enabled: boolean;
	    askPayments: boolean;
	    paymentGate: boolean;
	
	    static createFrom(source: any = {}) {
	        return new RememberedUnlockDTO(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.supported = source["supported"];
	        this.enabled = source["enabled"];
	        this.askPayments = source["askPayments"];
	        this.paymentGate = source["paymentGate"];
	    }
	}
	export class UpdateInfo {
	    current: string;
	    latest?: string;
	    url?: string;
	    newer: boolean;
	    manifest?: boolean;
	    important?: boolean;
	    components?: string[];
	
	    static createFrom(source: any = {}) {
	        return new UpdateInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.current = source["current"];
	        this.latest = source["latest"];
	        this.url = source["url"];
	        this.newer = source["newer"];
	        this.manifest = source["manifest"];
	        this.important = source["important"];
	        this.components = source["components"];
	    }
	}

}

export namespace nativecap {
	
	export class Source {
	    id: string;
	    kind: string;
	    title: string;
	    app?: string;
	    width: number;
	    height: number;
	    refreshHz?: number;
	    primary?: boolean;
	    minimized?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Source(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.kind = source["kind"];
	        this.title = source["title"];
	        this.app = source["app"];
	        this.width = source["width"];
	        this.height = source["height"];
	        this.refreshHz = source["refreshHz"];
	        this.primary = source["primary"];
	        this.minimized = source["minimized"];
	    }
	}

}

export namespace node {
	
	export class AccountImportInfo {
	    contacts: number;
	    rules: number;
	    profile: boolean;
	    spaces: number;
	
	    static createFrom(source: any = {}) {
	        return new AccountImportInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.contacts = source["contacts"];
	        this.rules = source["rules"];
	        this.profile = source["profile"];
	        this.spaces = source["spaces"];
	    }
	}
	export class AvatarSetDTO {
	    node: string;
	    poses: string[];
	
	    static createFrom(source: any = {}) {
	        return new AvatarSetDTO(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.node = source["node"];
	        this.poses = source["poses"];
	    }
	}
	export class ScrawlPointDTO {
	    t: number;
	    x: number;
	    y: number;
	
	    static createFrom(source: any = {}) {
	        return new ScrawlPointDTO(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.t = source["t"];
	        this.x = source["x"];
	        this.y = source["y"];
	    }
	}

	
	export class JoinedPeer {
	    peerId: string;
	    joinedAt: number;
	    connected: boolean;
	
	    static createFrom(source: any = {}) {
	        return new JoinedPeer(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.peerId = source["peerId"];
	        this.joinedAt = source["joinedAt"];
	        this.connected = source["connected"];
	    }
	}
	export class AccessStatus {
	    mode: string;
	    nextMode?: string;
	    link: string;
	    webLink: string;
	    linkError?: string;
	    secretFromConfig: boolean;
	    joined: JoinedPeer[];
	    network: string;
	
	    static createFrom(source: any = {}) {
	        return new AccessStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.mode = source["mode"];
	        this.nextMode = source["nextMode"];
	        this.link = source["link"];
	        this.webLink = source["webLink"];
	        this.linkError = source["linkError"];
	        this.secretFromConfig = source["secretFromConfig"];
	        this.joined = this.convertValues(source["joined"], JoinedPeer);
	        this.network = source["network"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class AnonymityStatus {
	    mode: string;
	    walletDirect: boolean;
	    running: string;
	    seenBy: string;
	    broken?: string;
	    proxy?: string;
	    relays?: string[];
	    restart?: boolean;
	    hasProxy: boolean;
	    hasRelay: boolean;
	    relayAvailable: boolean;
	    relayNote?: string;
	
	    static createFrom(source: any = {}) {
	        return new AnonymityStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.mode = source["mode"];
	        this.walletDirect = source["walletDirect"];
	        this.running = source["running"];
	        this.seenBy = source["seenBy"];
	        this.broken = source["broken"];
	        this.proxy = source["proxy"];
	        this.relays = source["relays"];
	        this.restart = source["restart"];
	        this.hasProxy = source["hasProxy"];
	        this.hasRelay = source["hasRelay"];
	        this.relayAvailable = source["relayAvailable"];
	        this.relayNote = source["relayNote"];
	    }
	}
	export class LANStatus {
	    mode: string;
	    state: string;
	    locked?: string;
	    nearby: string[];
	    overLan: string[];
	    outside: number;
	
	    static createFrom(source: any = {}) {
	        return new LANStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.mode = source["mode"];
	        this.state = source["state"];
	        this.locked = source["locked"];
	        this.nearby = source["nearby"];
	        this.overLan = source["overLan"];
	        this.outside = source["outside"];
	    }
	}
	export class BootstrapNode {
	    addr: string;
	    peerId: string;
	    link: string;
	    connected: boolean;
	    builtin?: boolean;
	    index?: number;
	    enabled: boolean;
	    kind?: string;
	    fromLink?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new BootstrapNode(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.addr = source["addr"];
	        this.peerId = source["peerId"];
	        this.link = source["link"];
	        this.connected = source["connected"];
	        this.builtin = source["builtin"];
	        this.index = source["index"];
	        this.enabled = source["enabled"];
	        this.kind = source["kind"];
	        this.fromLink = source["fromLink"];
	    }
	}
	export class BootstrapStatus {
	    builtIn: BootstrapNode[];
	    custom: BootstrapNode[];
	    peers: number;
	    protocol?: number;
	    seq?: number;
	    expires?: number;
	
	    static createFrom(source: any = {}) {
	        return new BootstrapStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.builtIn = this.convertValues(source["builtIn"], BootstrapNode);
	        this.custom = this.convertValues(source["custom"], BootstrapNode);
	        this.peers = source["peers"];
	        this.protocol = source["protocol"];
	        this.seq = source["seq"];
	        this.expires = source["expires"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class CallPathMember {
	    peer: string;
	    link: string;
	    relay: string;
	    relayAddr: string;
	    pingMs: number;
	    reason: string;
	    theirNat: string;
	
	    static createFrom(source: any = {}) {
	        return new CallPathMember(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.peer = source["peer"];
	        this.link = source["link"];
	        this.relay = source["relay"];
	        this.relayAddr = source["relayAddr"];
	        this.pingMs = source["pingMs"];
	        this.reason = source["reason"];
	        this.theirNat = source["theirNat"];
	    }
	}
	export class CallPath {
	    inCall: boolean;
	    members: CallPathMember[];
	    relayed: number;
	    reason: string;
	    hurts: string;
	    pingMs: number;
	    route: string;
	    nat: string;
	    mapped: boolean;
	    carrierNat: boolean;
	    listenPort: number;
	    sendKbps: number;
	    presetKbps: number;
	
	    static createFrom(source: any = {}) {
	        return new CallPath(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.inCall = source["inCall"];
	        this.members = this.convertValues(source["members"], CallPathMember);
	        this.relayed = source["relayed"];
	        this.reason = source["reason"];
	        this.hurts = source["hurts"];
	        this.pingMs = source["pingMs"];
	        this.route = source["route"];
	        this.nat = source["nat"];
	        this.mapped = source["mapped"];
	        this.carrierNat = source["carrierNat"];
	        this.listenPort = source["listenPort"];
	        this.sendKbps = source["sendKbps"];
	        this.presetKbps = source["presetKbps"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	
	export class CallRelay {
	    peerId: string;
	    addr: string;
	    connected: boolean;
	    pingMs: number;
	    pricePerMb: number;
	    mine: boolean;
	    guard: boolean;
	    carrying: number;
	
	    static createFrom(source: any = {}) {
	        return new CallRelay(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.peerId = source["peerId"];
	        this.addr = source["addr"];
	        this.connected = source["connected"];
	        this.pingMs = source["pingMs"];
	        this.pricePerMb = source["pricePerMb"];
	        this.mine = source["mine"];
	        this.guard = source["guard"];
	        this.carrying = source["carrying"];
	    }
	}
	export class GroupCall {
	    room?: string;
	    members?: string[];
	    callId: string;
	    coordinator: string;
	    from: string;
	    startedAt: number;
	    lastSeen: number;
	
	    static createFrom(source: any = {}) {
	        return new GroupCall(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.room = source["room"];
	        this.members = source["members"];
	        this.callId = source["callId"];
	        this.coordinator = source["coordinator"];
	        this.from = source["from"];
	        this.startedAt = source["startedAt"];
	        this.lastSeen = source["lastSeen"];
	    }
	}
	export class ChannelDTO {
	    id: string;
	    name: string;
	    voice: boolean;
	    topic?: string;
	    readOnly: boolean;
	    broadcast?: boolean;
	    position: number;
	    parent?: string;
	    category?: boolean;
	    slowSecs?: number;
	    open?: string;
	    overrides?: convlog.Override[];
	    unread: number;
	    lastTs: number;
	    mentions?: number;
	    last?: convlog.Message;
	    canSend: boolean;
	    canJoin: boolean;
	    call?: GroupCall;
	
	    static createFrom(source: any = {}) {
	        return new ChannelDTO(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.voice = source["voice"];
	        this.topic = source["topic"];
	        this.readOnly = source["readOnly"];
	        this.broadcast = source["broadcast"];
	        this.position = source["position"];
	        this.parent = source["parent"];
	        this.category = source["category"];
	        this.slowSecs = source["slowSecs"];
	        this.open = source["open"];
	        this.overrides = this.convertValues(source["overrides"], convlog.Override);
	        this.unread = source["unread"];
	        this.lastTs = source["lastTs"];
	        this.mentions = source["mentions"];
	        this.last = this.convertValues(source["last"], convlog.Message);
	        this.canSend = source["canSend"];
	        this.canJoin = source["canJoin"];
	        this.call = this.convertValues(source["call"], GroupCall);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class VoiceMemberDTO {
	    peerId: string;
	    muted: boolean;
	    camera?: boolean;
	    stream?: boolean;

	    static createFrom(source: any = {}) {
	        return new VoiceMemberDTO(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.peerId = source["peerId"];
	        this.muted = source["muted"];
	        this.camera = source["camera"];
	        this.stream = source["stream"];
	    }
	}
	export class ChannelSpec {
	    id: string;
	    name: string;
	    voice: boolean;
	    topic: string;
	    readOnly: boolean;
	    broadcast?: boolean;
	    position: number;
	    parent: string;
	    category: boolean;
	    slowSecs: number;
	    open: string;
	    overrides: convlog.Override[];
	
	    static createFrom(source: any = {}) {
	        return new ChannelSpec(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.voice = source["voice"];
	        this.topic = source["topic"];
	        this.readOnly = source["readOnly"];
	        this.broadcast = source["broadcast"];
	        this.position = source["position"];
	        this.parent = source["parent"];
	        this.category = source["category"];
	        this.slowSecs = source["slowSecs"];
	        this.open = source["open"];
	        this.overrides = this.convertValues(source["overrides"], convlog.Override);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class ChatLink {
	    url: string;
	    messageId: string;
	    author: string;
	    mine: boolean;
	    ts: number;
	
	    static createFrom(source: any = {}) {
	        return new ChatLink(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.url = source["url"];
	        this.messageId = source["messageId"];
	        this.author = source["author"];
	        this.mine = source["mine"];
	        this.ts = source["ts"];
	    }
	}
	export class ChatAttachments {
	    media: convlog.Message[];
	    files: convlog.Message[];
	    links: ChatLink[];
	
	    static createFrom(source: any = {}) {
	        return new ChatAttachments(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.media = this.convertValues(source["media"], convlog.Message);
	        this.files = this.convertValues(source["files"], convlog.Message);
	        this.links = this.convertValues(source["links"], ChatLink);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	
	export class ChatPage {
	    messages: convlog.Message[];
	    next: string;
	
	    static createFrom(source: any = {}) {
	        return new ChatPage(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.messages = this.convertValues(source["messages"], convlog.Message);
	        this.next = source["next"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class ChatRef {
	    kind: string;
	    id: string;
	    channel?: string;
	
	    static createFrom(source: any = {}) {
	        return new ChatRef(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.kind = source["kind"];
	        this.id = source["id"];
	        this.channel = source["channel"];
	    }
	}
	export class ConnectionReport {
	    text: string;
	    full: string;
	    country: string;
	    provider: string;
	    version: string;
	
	    static createFrom(source: any = {}) {
	        return new ConnectionReport(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.text = source["text"];
	        this.full = source["full"];
	        this.country = source["country"];
	        this.provider = source["provider"];
	        this.version = source["version"];
	    }
	}
	export class ConvCan {
	    send: boolean;
	    files: boolean;
	    links: boolean;
	    threads: boolean;
	    react: boolean;
	    pin: boolean;
	    manage: boolean;
	    channels: boolean;
	    roles: boolean;
	    invite: boolean;
	    call: boolean;
	    stream: boolean;
	    slowFree?: boolean;
	    info?: boolean;
	    mentionAll?: boolean;
	    mutedUntil?: number;
	
	    static createFrom(source: any = {}) {
	        return new ConvCan(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.send = source["send"];
	        this.files = source["files"];
	        this.links = source["links"];
	        this.threads = source["threads"];
	        this.react = source["react"];
	        this.pin = source["pin"];
	        this.manage = source["manage"];
	        this.channels = source["channels"];
	        this.roles = source["roles"];
	        this.invite = source["invite"];
	        this.call = source["call"];
	        this.stream = source["stream"];
	        this.slowFree = source["slowFree"];
	        this.info = source["info"];
	        this.mentionAll = source["mentionAll"];
	        this.mutedUntil = source["mutedUntil"];
	    }
	}
	export class ConversationDTO {
	    ref: ChatRef;
	    conv: string;
	    title?: string;
	    last?: convlog.Message;
	    lastTs: number;
	    unread: number;
	    mutedUntil?: number;
	    request: boolean;
	    upgraded: boolean;
	    kind: string;
	    name: string;
	    description?: string;
	    peerId?: string;
	    pubKey?: string;
	    avatar?: string;
	    online: boolean;
	    blocked: boolean;
	    role?: string;
	    members?: number;
	    can: ConvCan;
	    pending?: string;
	    requests?: number;
	
	    static createFrom(source: any = {}) {
	        return new ConversationDTO(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ref = this.convertValues(source["ref"], ChatRef);
	        this.conv = source["conv"];
	        this.title = source["title"];
	        this.last = this.convertValues(source["last"], convlog.Message);
	        this.lastTs = source["lastTs"];
	        this.unread = source["unread"];
	        this.mutedUntil = source["mutedUntil"];
	        this.request = source["request"];
	        this.upgraded = source["upgraded"];
	        this.kind = source["kind"];
	        this.name = source["name"];
	        this.description = source["description"];
	        this.peerId = source["peerId"];
	        this.pubKey = source["pubKey"];
	        this.avatar = source["avatar"];
	        this.online = source["online"];
	        this.blocked = source["blocked"];
	        this.role = source["role"];
	        this.members = source["members"];
	        this.can = this.convertValues(source["can"], ConvCan);
	        this.pending = source["pending"];
	        this.requests = source["requests"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class CountryStatus {
	    protocol: number;
	    code?: string;
	    source?: string;
	    detected?: string;
	    auto?: string;
	    suggested?: string;
	
	    static createFrom(source: any = {}) {
	        return new CountryStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.protocol = source["protocol"];
	        this.code = source["code"];
	        this.source = source["source"];
	        this.detected = source["detected"];
	        this.auto = source["auto"];
	        this.suggested = source["suggested"];
	    }
	}
	export class ExitClientDTO {
	    id: string;
	    label: string;
	    byLink: boolean;
	    streams: number;
	
	    static createFrom(source: any = {}) {
	        return new ExitClientDTO(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.label = source["label"];
	        this.byLink = source["byLink"];
	        this.streams = source["streams"];
	    }
	}
	export class ExitKnownDTO {
	    id: string;
	    label: string;
	    since: number;
	
	    static createFrom(source: any = {}) {
	        return new ExitKnownDTO(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.label = source["label"];
	        this.since = source["since"];
	    }
	}
	export class ExitNode {
	    peerId: string;
	    pricePerMb: number;
	    freeTestKb: number;
	    claimedKbps: number;
	    measuredKbps: number;
	    latencyMs: number;
	    score: number;
	    probes: number;
	    successes: number;
	    domainsTried: number;
	    domainsOk: number;
	    lastProbe: number;
	    paymentRequired: boolean;
	    connected: boolean;
	    expiresAt: number;
	
	    static createFrom(source: any = {}) {
	        return new ExitNode(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.peerId = source["peerId"];
	        this.pricePerMb = source["pricePerMb"];
	        this.freeTestKb = source["freeTestKb"];
	        this.claimedKbps = source["claimedKbps"];
	        this.measuredKbps = source["measuredKbps"];
	        this.latencyMs = source["latencyMs"];
	        this.score = source["score"];
	        this.probes = source["probes"];
	        this.successes = source["successes"];
	        this.domainsTried = source["domainsTried"];
	        this.domainsOk = source["domainsOk"];
	        this.lastProbe = source["lastProbe"];
	        this.paymentRequired = source["paymentRequired"];
	        this.connected = source["connected"];
	        this.expiresAt = source["expiresAt"];
	    }
	}
	export class ExitPaymentStatus {
	    active: boolean;
	    canPay: boolean;
	    pricePerGb: string;
	    remainingGb: number;
	    needsPayment: boolean;
	    autoPay: boolean;
	    chunkUsdt: string;
	    chunkGb: number;
	    dailyCapUsdt: string;
	    payAsset: string;
	    takesTon: boolean;
	    chunkTon: string;
	    spentTodayUsdt: string;
	    pending: boolean;
	    note: string;
	    lastError: string;
	    paysByVault: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ExitPaymentStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.active = source["active"];
	        this.canPay = source["canPay"];
	        this.pricePerGb = source["pricePerGb"];
	        this.remainingGb = source["remainingGb"];
	        this.needsPayment = source["needsPayment"];
	        this.autoPay = source["autoPay"];
	        this.chunkUsdt = source["chunkUsdt"];
	        this.chunkGb = source["chunkGb"];
	        this.dailyCapUsdt = source["dailyCapUsdt"];
	        this.payAsset = source["payAsset"];
	        this.takesTon = source["takesTon"];
	        this.chunkTon = source["chunkTon"];
	        this.spentTodayUsdt = source["spentTodayUsdt"];
	        this.pending = source["pending"];
	        this.note = source["note"];
	        this.lastError = source["lastError"];
	        this.paysByVault = source["paysByVault"];
	    }
	}
	export class ExitWaitDTO {
	    id: string;
	    since: number;
	    last: number;
	    tries: number;
	
	    static createFrom(source: any = {}) {
	        return new ExitWaitDTO(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.since = source["since"];
	        this.last = source["last"];
	        this.tries = source["tries"];
	    }
	}
	
	export class GroupDTO {
	    id: string;
	    title: string;
	    description: string;
	    kind: string;
	    readOnly: boolean;
	    creator: string;
	    createdAt: number;
	    members: number;
	    myRole: string;
	    closed?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new GroupDTO(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.title = source["title"];
	        this.description = source["description"];
	        this.kind = source["kind"];
	        this.readOnly = source["readOnly"];
	        this.creator = source["creator"];
	        this.createdAt = source["createdAt"];
	        this.members = source["members"];
	        this.myRole = source["myRole"];
	        this.closed = source["closed"];
	    }
	}
	export class GroupFileDTO {
	    id: string;
	    name: string;
	    size: number;
	    mime?: string;
	    thumb?: string;
	    tw?: number;
	    th?: number;
	    channel?: string;
	    thread?: string;
	
	    static createFrom(source: any = {}) {
	        return new GroupFileDTO(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.size = source["size"];
	        this.mime = source["mime"];
	        this.thumb = source["thumb"];
	        this.tw = source["tw"];
	        this.th = source["th"];
	        this.channel = source["channel"];
	        this.thread = source["thread"];
	    }
	}
	export class GroupLookDTO {
	    preset: string;
	    fid?: string;
	    by?: string;
	    at?: number;
	
	    static createFrom(source: any = {}) {
	        return new GroupLookDTO(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.preset = source["preset"];
	        this.fid = source["fid"];
	        this.by = source["by"];
	        this.at = source["at"];
	    }
	}
	export class GroupInviteDTO {
	    n: string;
	    label?: string;
	    exp: number;
	    uses?: number;
	    used: number;
	    role?: string;
	    approval?: boolean;
	    issuer: string;
	    mine: boolean;
	    state: string;
	    link?: string;
	    webLink?: string;
	    canRevoke: boolean;
	
	    static createFrom(source: any = {}) {
	        return new GroupInviteDTO(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.n = source["n"];
	        this.label = source["label"];
	        this.exp = source["exp"];
	        this.uses = source["uses"];
	        this.used = source["used"];
	        this.role = source["role"];
	        this.approval = source["approval"];
	        this.issuer = source["issuer"];
	        this.mine = source["mine"];
	        this.state = source["state"];
	        this.link = source["link"];
	        this.webLink = source["webLink"];
	        this.canRevoke = source["canRevoke"];
	    }
	}
	export class GroupInvitePreview {
	    groupId: string;
	    title: string;
	    kind: string;
	    members: number;
	    approval?: boolean;
	    exp?: number;
	    expired?: boolean;
	    joined?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new GroupInvitePreview(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.groupId = source["groupId"];
	        this.title = source["title"];
	        this.kind = source["kind"];
	        this.members = source["members"];
	        this.approval = source["approval"];
	        this.exp = source["exp"];
	        this.expired = source["expired"];
	        this.joined = source["joined"];
	    }
	}
	export class GroupInviteSpec {
	    label: string;
	    hours: number;
	    uses: number;
	    role: string;
	    approval: boolean;
	
	    static createFrom(source: any = {}) {
	        return new GroupInviteSpec(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.label = source["label"];
	        this.hours = source["hours"];
	        this.uses = source["uses"];
	        this.role = source["role"];
	        this.approval = source["approval"];
	    }
	}
	export class GroupJoinRequestDTO {
	    peerId: string;
	    ts: number;
	    invite?: string;
	    name?: string;
	    avatar?: string;
	
	    static createFrom(source: any = {}) {
	        return new GroupJoinRequestDTO(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.peerId = source["peerId"];
	        this.ts = source["ts"];
	        this.invite = source["invite"];
	        this.name = source["name"];
	        this.avatar = source["avatar"];
	    }
	}
	export class GroupMemberDTO {
	    peerId: string;
	    role: string;
	    roleTitle?: string;
	    roleColor?: number;
	    joinedAt: number;
	    isMe: boolean;
	    online: boolean;
	    canKick: boolean;
	    canBan: boolean;
	    roles?: string[];
	    canTransfer: boolean;
	    timeout?: number;
	    canTimeout: boolean;
	    name?: string;
	    avatar?: string;
	    canAddContact?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new GroupMemberDTO(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.peerId = source["peerId"];
	        this.role = source["role"];
	        this.roleTitle = source["roleTitle"];
	        this.roleColor = source["roleColor"];
	        this.joinedAt = source["joinedAt"];
	        this.isMe = source["isMe"];
	        this.online = source["online"];
	        this.canKick = source["canKick"];
	        this.canBan = source["canBan"];
	        this.roles = source["roles"];
	        this.canTransfer = source["canTransfer"];
	        this.timeout = source["timeout"];
	        this.canTimeout = source["canTimeout"];
	        this.name = source["name"];
	        this.avatar = source["avatar"];
	        this.canAddContact = source["canAddContact"];
	    }
	}
	export class GroupMessageDTO {
	    id: string;
	    groupId: string;
	    sender: string;
	    text: string;
	    timestamp: number;
	    isMine: boolean;
	    delivered: number;
	    queued: number;
	    failed: number;
	    file?: GroupFileDTO;
	    verified: boolean;
	
	    static createFrom(source: any = {}) {
	        return new GroupMessageDTO(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.groupId = source["groupId"];
	        this.sender = source["sender"];
	        this.text = source["text"];
	        this.timestamp = source["timestamp"];
	        this.isMine = source["isMine"];
	        this.delivered = source["delivered"];
	        this.queued = source["queued"];
	        this.failed = source["failed"];
	        this.file = this.convertValues(source["file"], GroupFileDTO);
	        this.verified = source["verified"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class GroupRoleDTO {
	    id: string;
	    title: string;
	    color: number;
	    rank: number;
	    perms: number;
	    builtin: boolean;
	    members: number;
	    canEdit: boolean;
	    canRemove: boolean;
	
	    static createFrom(source: any = {}) {
	        return new GroupRoleDTO(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.title = source["title"];
	        this.color = source["color"];
	        this.rank = source["rank"];
	        this.perms = source["perms"];
	        this.builtin = source["builtin"];
	        this.members = source["members"];
	        this.canEdit = source["canEdit"];
	        this.canRemove = source["canRemove"];
	    }
	}
	export class GroupSnapshotInfo {
	    group: GroupDTO;
	    events: number;
	
	    static createFrom(source: any = {}) {
	        return new GroupSnapshotInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.group = this.convertValues(source["group"], GroupDTO);
	        this.events = source["events"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class GuardServer {
	    peerId: string;
	    addr?: string;
	    connected: boolean;
	    pinned?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new GuardServer(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.peerId = source["peerId"];
	        this.addr = source["addr"];
	        this.connected = source["connected"];
	        this.pinned = source["pinned"];
	    }
	}
	export class GuardStatus {
	    mode: string;
	    active: boolean;
	    connected: number;
	    wanted: number;
	    guards: GuardServer[];
	    country?: string;
	    stoodDown?: boolean;
	    pinned: BootstrapNode[];
	
	    static createFrom(source: any = {}) {
	        return new GuardStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.mode = source["mode"];
	        this.active = source["active"];
	        this.connected = source["connected"];
	        this.wanted = source["wanted"];
	        this.guards = this.convertValues(source["guards"], GuardServer);
	        this.country = source["country"];
	        this.stoodDown = source["stoodDown"];
	        this.pinned = this.convertValues(source["pinned"], BootstrapNode);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class InviteInfo {
	    peerId: string;
	    private: boolean;
	    addrs: number;
	    relays: number;
	    protocol: number;
	    server: boolean;
	    sni?: string;
	
	    static createFrom(source: any = {}) {
	        return new InviteInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.peerId = source["peerId"];
	        this.private = source["private"];
	        this.addrs = source["addrs"];
	        this.relays = source["relays"];
	        this.protocol = source["protocol"];
	        this.server = source["server"];
	        this.sni = source["sni"];
	    }
	}
	
	export class Privacy {
	    messages: string;
	    calls: string;
	
	    static createFrom(source: any = {}) {
	        return new Privacy(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.messages = source["messages"];
	        this.calls = source["calls"];
	    }
	}
	export class ProbeReport {
	    ok: boolean;
	    latencyMs: number;
	    measuredKbps: number;
	    domainsTried: number;
	    domainsOk: number;
	    paymentRequired: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ProbeReport(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ok = source["ok"];
	        this.latencyMs = source["latencyMs"];
	        this.measuredKbps = source["measuredKbps"];
	        this.domainsTried = source["domainsTried"];
	        this.domainsOk = source["domainsOk"];
	        this.paymentRequired = source["paymentRequired"];
	    }
	}
	export class ProxyStatus {
	    proxy: string;
	    callRoute: string;
	    running: string;
	    runningCallRoute: string;
	    restart: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ProxyStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.proxy = source["proxy"];
	        this.callRoute = source["callRoute"];
	        this.running = source["running"];
	        this.runningCallRoute = source["runningCallRoute"];
	        this.restart = source["restart"];
	    }
	}
	export class Reach {
	    ok: boolean;
	    ms: number;
	    code?: string;
	    reason?: string;
	
	    static createFrom(source: any = {}) {
	        return new Reach(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ok = source["ok"];
	        this.ms = source["ms"];
	        this.code = source["code"];
	        this.reason = source["reason"];
	    }
	}
	export class DeviceStateDTO {
	    devices: number;
	    primary: boolean;
	    readOnly: boolean;
	    banner?: string;
	    revoked?: boolean;
	    erase?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new DeviceStateDTO(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.devices = source["devices"];
	        this.primary = source["primary"];
	        this.readOnly = source["readOnly"];
	        this.banner = source["banner"];
	        this.revoked = source["revoked"];
	        this.erase = source["erase"];
	    }
	}
	export class DeviceDTO {
	    id?: string;
	    label?: string;
	    primary: boolean;
	    this: boolean;
	    added: number;
	
	    static createFrom(source: any = {}) {
	        return new DeviceDTO(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.label = source["label"];
	        this.primary = source["primary"];
	        this.this = source["this"];
	        this.added = source["added"];
	    }
	}
	export class RelaySettingsDTO {
	    server: boolean;
	    private: boolean;
	    signalingOnly: boolean;
	    allowedPeers: string[];
	    relays: string[];
	    listenPort: number;
	
	    static createFrom(source: any = {}) {
	        return new RelaySettingsDTO(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.server = source["server"];
	        this.private = source["private"];
	        this.signalingOnly = source["signalingOnly"];
	        this.allowedPeers = source["allowedPeers"];
	        this.relays = source["relays"];
	        this.listenPort = source["listenPort"];
	    }
	}
	export class RelayUse {
	    addr: string;
	    peerId: string;
	    connected: boolean;
	
	    static createFrom(source: any = {}) {
	        return new RelayUse(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.addr = source["addr"];
	        this.peerId = source["peerId"];
	        this.connected = source["connected"];
	    }
	}
	export class RelayStatus {
	    settings: RelaySettingsDTO;
	    chosen: boolean;
	    link: string;
	    webLink: string;
	    addr: string;
	    nat: string;
	    mapped: boolean;
	    reason: string;
	    code: string;
	    restartNeeded: boolean;
	    activeCircuits: number;
	    bytesRouted: number;
	    forwarded: number;
	    accessRefused: number;
	    using: RelayUse[];
	
	    static createFrom(source: any = {}) {
	        return new RelayStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.settings = this.convertValues(source["settings"], RelaySettingsDTO);
	        this.chosen = source["chosen"];
	        this.link = source["link"];
	        this.webLink = source["webLink"];
	        this.addr = source["addr"];
	        this.nat = source["nat"];
	        this.mapped = source["mapped"];
	        this.reason = source["reason"];
	        this.code = source["code"];
	        this.restartNeeded = source["restartNeeded"];
	        this.activeCircuits = source["activeCircuits"];
	        this.bytesRouted = source["bytesRouted"];
	        this.forwarded = source["forwarded"];
	        this.accessRefused = source["accessRefused"];
	        this.using = this.convertValues(source["using"], RelayUse);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	
	export class SavedExit {
	    peerId: string;
	    name?: string;
	    favorite: boolean;
	    addr?: string;
	    sessions: number;
	    bytesRx: number;
	    bytesTx: number;
	    refused: number;
	    refusedBy?: Record<string, number>;
	    lastUsed: number;
	    lastReadyMs?: number;
	    lastState?: string;
	    pricePerMb: number;
	    priceKnown: boolean;
	    remaining?: number;
	    remainingAt?: number;
	    active: boolean;
	    countryCode?: string;
	    city?: string;
	
	    static createFrom(source: any = {}) {
	        return new SavedExit(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.peerId = source["peerId"];
	        this.name = source["name"];
	        this.favorite = source["favorite"];
	        this.addr = source["addr"];
	        this.sessions = source["sessions"];
	        this.bytesRx = source["bytesRx"];
	        this.bytesTx = source["bytesTx"];
	        this.refused = source["refused"];
	        this.refusedBy = source["refusedBy"];
	        this.lastUsed = source["lastUsed"];
	        this.lastReadyMs = source["lastReadyMs"];
	        this.lastState = source["lastState"];
	        this.pricePerMb = source["pricePerMb"];
	        this.priceKnown = source["priceKnown"];
	        this.remaining = source["remaining"];
	        this.remainingAt = source["remainingAt"];
	        this.active = source["active"];
	        this.countryCode = source["countryCode"];
	        this.city = source["city"];
	    }
	}
	export class PollRequest {
	    question: string;
	    options: string[];
	    multi: boolean;
	    closesAt?: number;
	    replyTo?: string;
	    thread?: string;
	
	    static createFrom(source: any = {}) {
	        return new PollRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.question = source["question"];
	        this.options = source["options"];
	        this.multi = source["multi"];
	        this.closesAt = source["closesAt"];
	        this.replyTo = source["replyTo"];
	        this.thread = source["thread"];
	    }
	}
	export class SendRequest {
	    text: string;
	    replyTo?: string;
	    thread?: string;
	    mentions?: string[];
	    mentionAll?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new SendRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.text = source["text"];
	        this.replyTo = source["replyTo"];
	        this.thread = source["thread"];
	        this.mentions = source["mentions"];
	        this.mentionAll = source["mentionAll"];
	    }
	}
	export class VoiceClipDTO {
	    audio?: string;
	    fetching?: boolean;
	    failed?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new VoiceClipDTO(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.audio = source["audio"];
	        this.fetching = source["fetching"];
	        this.failed = source["failed"];
	    }
	}
	export class VoiceRequest {
	    audio: string;
	    levels?: string;
	    replyTo?: string;
	    thread?: string;
	
	    static createFrom(source: any = {}) {
	        return new VoiceRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.audio = source["audio"];
	        this.levels = source["levels"];
	        this.replyTo = source["replyTo"];
	        this.thread = source["thread"];
	    }
	}
	export class SettingsDTO {
	    directSocket: boolean;
	    socketBufferMb: number;
	
	    static createFrom(source: any = {}) {
	        return new SettingsDTO(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.directSocket = source["directSocket"];
	        this.socketBufferMb = source["socketBufferMb"];
	    }
	}
	export class SharingAccess {
	    link: string;
	    web: string;
	    anyUntil: number;
	    clients: ExitClientDTO[];
	    waiting: ExitWaitDTO[];
	    confirmed: ExitKnownDTO[];
	
	    static createFrom(source: any = {}) {
	        return new SharingAccess(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.link = source["link"];
	        this.web = source["web"];
	        this.anyUntil = source["anyUntil"];
	        this.clients = this.convertValues(source["clients"], ExitClientDTO);
	        this.waiting = this.convertValues(source["waiting"], ExitWaitDTO);
	        this.confirmed = this.convertValues(source["confirmed"], ExitKnownDTO);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class SharingConfig {
	    pricePerMb: number;
	    freeTestKb: number;
	    uploadKbps: number;
	    freePeers: string[];
	
	    static createFrom(source: any = {}) {
	        return new SharingConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.pricePerMb = source["pricePerMb"];
	        this.freeTestKb = source["freeTestKb"];
	        this.uploadKbps = source["uploadKbps"];
	        this.freePeers = source["freePeers"];
	    }
	}
	export class SharingStatus {
	    enabled: boolean;
	    config: SharingConfig;
	    lastPublish: number;
	    expiresAt: number;
	    lastError: string;
	    accepted: number;
	    refused: number;
	    refusedBy: Record<string, number>;
	    bytes: number;
	    paymentsReady: boolean;
	    payAddress: string;
	    earnedUsdt: string;
	    access?: SharingAccess;
	
	    static createFrom(source: any = {}) {
	        return new SharingStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.enabled = source["enabled"];
	        this.config = this.convertValues(source["config"], SharingConfig);
	        this.lastPublish = source["lastPublish"];
	        this.expiresAt = source["expiresAt"];
	        this.lastError = source["lastError"];
	        this.accepted = source["accepted"];
	        this.refused = source["refused"];
	        this.refusedBy = source["refusedBy"];
	        this.bytes = source["bytes"];
	        this.paymentsReady = source["paymentsReady"];
	        this.payAddress = source["payAddress"];
	        this.earnedUsdt = source["earnedUsdt"];
	        this.access = this.convertValues(source["access"], SharingAccess);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class SiteCheck {
	    host: string;
	    direct: Reach;
	    exit?: Reach;
	
	    static createFrom(source: any = {}) {
	        return new SiteCheck(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.host = source["host"];
	        this.direct = this.convertValues(source["direct"], Reach);
	        this.exit = this.convertValues(source["exit"], Reach);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class SiteLists {
	    selected: string[];
	    custom: string[];
	    chosen: boolean;
	
	    static createFrom(source: any = {}) {
	        return new SiteLists(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.selected = source["selected"];
	        this.custom = source["custom"];
	        this.chosen = source["chosen"];
	    }
	}
	export class StreamStatsDTO {
	    own: boolean;
	    unitsSent: number;
	    delivered: number;
	    lost: number;
	    nacked: number;
	    retransmitted: number;
	    recovered: number;
	    sendKbps: number;
	    videoSent: number;
	    videoDropped: number;
	    videoFailed: number;
	    keyframesServed: number;
	    netDroppedOut: number;
	    netDroppedIn: number;
	
	    static createFrom(source: any = {}) {
	        return new StreamStatsDTO(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.own = source["own"];
	        this.unitsSent = source["unitsSent"];
	        this.delivered = source["delivered"];
	        this.lost = source["lost"];
	        this.nacked = source["nacked"];
	        this.retransmitted = source["retransmitted"];
	        this.recovered = source["recovered"];
	        this.sendKbps = source["sendKbps"];
	        this.videoSent = source["videoSent"];
	        this.videoDropped = source["videoDropped"];
	        this.videoFailed = source["videoFailed"];
	        this.keyframesServed = source["keyframesServed"];
	        this.netDroppedOut = source["netDroppedOut"];
	        this.netDroppedIn = source["netDroppedIn"];
	    }
	}
	export class VPNSession {
	    id: string;
	    peerId: string;
	    addr?: string;
	    startedAt: number;
	    endedAt?: number;
	    updatedAt: number;
	    readyMs?: number;
	    bytesRx: number;
	    bytesTx: number;
	    refused: number;
	    refusedBy?: Record<string, number>;
	    lastState?: string;
	    pricePerMb: number;
	    priceKnown: boolean;
	    remaining?: number;
	    remainingAt?: number;
	    endReason?: string;
	    active: boolean;
	
	    static createFrom(source: any = {}) {
	        return new VPNSession(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.peerId = source["peerId"];
	        this.addr = source["addr"];
	        this.startedAt = source["startedAt"];
	        this.endedAt = source["endedAt"];
	        this.updatedAt = source["updatedAt"];
	        this.readyMs = source["readyMs"];
	        this.bytesRx = source["bytesRx"];
	        this.bytesTx = source["bytesTx"];
	        this.refused = source["refused"];
	        this.refusedBy = source["refusedBy"];
	        this.lastState = source["lastState"];
	        this.pricePerMb = source["pricePerMb"];
	        this.priceKnown = source["priceKnown"];
	        this.remaining = source["remaining"];
	        this.remainingAt = source["remainingAt"];
	        this.endReason = source["endReason"];
	        this.active = source["active"];
	    }
	}
	export class VPNSwitch {
	    from: string;
	    to: string;
	    reason: string;
	    at: number;
	
	    static createFrom(source: any = {}) {
	        return new VPNSwitch(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.from = source["from"];
	        this.to = source["to"];
	        this.reason = source["reason"];
	        this.at = source["at"];
	    }
	}
	export class VPNStatus {
	    running: boolean;
	    listenAddr: string;
	    relayPeerId: string;
	    activeConns: number;
	    bytesRx: number;
	    bytesTx: number;
	    tunnelReady: boolean;
	    tunnelNotice: string;
	    exitState: string;
	    autoSwitch: boolean;
	    searching: boolean;
	    switches: number;
	    lastSwitch: VPNSwitch;
	    refused: number;
	    lastRefusalReason: string;
	    lastRefusalHost: string;
	    lastRefusalAt: number;
	    wholeComputer: boolean;
	    wholeComputerSupported: boolean;
	    wholeComputerError: string;
	    killSwitch: boolean;
	    blocked: boolean;
	
	    static createFrom(source: any = {}) {
	        return new VPNStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.running = source["running"];
	        this.listenAddr = source["listenAddr"];
	        this.relayPeerId = source["relayPeerId"];
	        this.activeConns = source["activeConns"];
	        this.bytesRx = source["bytesRx"];
	        this.bytesTx = source["bytesTx"];
	        this.tunnelReady = source["tunnelReady"];
	        this.tunnelNotice = source["tunnelNotice"];
	        this.exitState = source["exitState"];
	        this.autoSwitch = source["autoSwitch"];
	        this.searching = source["searching"];
	        this.switches = source["switches"];
	        this.lastSwitch = this.convertValues(source["lastSwitch"], VPNSwitch);
	        this.refused = source["refused"];
	        this.lastRefusalReason = source["lastRefusalReason"];
	        this.lastRefusalHost = source["lastRefusalHost"];
	        this.lastRefusalAt = source["lastRefusalAt"];
	        this.wholeComputer = source["wholeComputer"];
	        this.wholeComputerSupported = source["wholeComputerSupported"];
	        this.wholeComputerError = source["wholeComputerError"];
	        this.killSwitch = source["killSwitch"];
	        this.blocked = source["blocked"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

	export class VolunteerStatus {
	    protocol: number;
	    enabled: boolean;
	    alwaysOn: boolean;
	    checked: boolean;
	    offer: boolean;
	    failed: string[];
	    diskMB: number;
	    trafficMB: number;
	    published: boolean;
	    drainUntil: number;
	    retryMinutes?: number;
	
	    static createFrom(source: any = {}) {
	        return new VolunteerStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.protocol = source["protocol"];
	        this.enabled = source["enabled"];
	        this.alwaysOn = source["alwaysOn"];
	        this.checked = source["checked"];
	        this.offer = source["offer"];
	        this.failed = source["failed"];
	        this.diskMB = source["diskMB"];
	        this.trafficMB = source["trafficMB"];
	        this.published = source["published"];
	        this.drainUntil = source["drainUntil"];
	        this.retryMinutes = source["retryMinutes"];
	    }
	}
}

