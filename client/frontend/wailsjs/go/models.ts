export namespace main {
	
	export class ServerCert {
	    url: string;
	    https: boolean;
	    fingerprint: string;
	    trusted: boolean;
	    changed: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ServerCert(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.url = source["url"];
	        this.https = source["https"];
	        this.fingerprint = source["fingerprint"];
	        this.trusted = source["trusted"];
	        this.changed = source["changed"];
	    }
	}
	export class Settings {
	    serverUrl: string;
	    username: string;
	    hasToken: boolean;
	    profile: string;
	
	    static createFrom(source: any = {}) {
	        return new Settings(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.serverUrl = source["serverUrl"];
	        this.username = source["username"];
	        this.hasToken = source["hasToken"];
	        this.profile = source["profile"];
	    }
	}

}

export namespace net {
	
	export class RestoreResult {
	    // Go type: time
	    backupCreatedAt: any;
	    previousDataDir: string;
	
	    static createFrom(source: any = {}) {
	        return new RestoreResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.backupCreatedAt = this.convertValues(source["backupCreatedAt"], null);
	        this.previousDataDir = source["previousDataDir"];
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

export namespace protocol {
	
	export class AdminPending {
	    pendingUsers: number;
	    resetRequests: number;
	
	    static createFrom(source: any = {}) {
	        return new AdminPending(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.pendingUsers = source["pendingUsers"];
	        this.resetRequests = source["resetRequests"];
	    }
	}
	export class AdminUser {
	    id: number;
	    username: string;
	    displayName: string;
	    online: boolean;
	    isAdmin: boolean;
	    mustChangePassword?: boolean;
	    disabled?: boolean;
	    avatarVer?: number;
	    status: string;
	    resetRequested: boolean;
	    // Go type: time
	    createdAt: any;
	
	    static createFrom(source: any = {}) {
	        return new AdminUser(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.username = source["username"];
	        this.displayName = source["displayName"];
	        this.online = source["online"];
	        this.isAdmin = source["isAdmin"];
	        this.mustChangePassword = source["mustChangePassword"];
	        this.disabled = source["disabled"];
	        this.avatarVer = source["avatarVer"];
	        this.status = source["status"];
	        this.resetRequested = source["resetRequested"];
	        this.createdAt = this.convertValues(source["createdAt"], null);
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
	export class Attachment {
	    id: number;
	    name: string;
	    size: number;
	    mime: string;
	    isImage: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Attachment(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.size = source["size"];
	        this.mime = source["mime"];
	        this.isImage = source["isImage"];
	    }
	}
	export class Channel {
	    id: number;
	    type: string;
	    name: string;
	    peerId?: number;
	    createdBy?: number;
	    memberCount: number;
	    isDefault?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Channel(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.type = source["type"];
	        this.name = source["name"];
	        this.peerId = source["peerId"];
	        this.createdBy = source["createdBy"];
	        this.memberCount = source["memberCount"];
	        this.isDefault = source["isDefault"];
	    }
	}
	export class Message {
	    id: number;
	    channelId: number;
	    senderId: number;
	    text: string;
	    attachments: Attachment[];
	    // Go type: time
	    createdAt: any;
	    deleted?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Message(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.channelId = source["channelId"];
	        this.senderId = source["senderId"];
	        this.text = source["text"];
	        this.attachments = this.convertValues(source["attachments"], Attachment);
	        this.createdAt = this.convertValues(source["createdAt"], null);
	        this.deleted = source["deleted"];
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
	export class User {
	    id: number;
	    username: string;
	    displayName: string;
	    online: boolean;
	    isAdmin: boolean;
	    mustChangePassword?: boolean;
	    disabled?: boolean;
	    avatarVer?: number;
	
	    static createFrom(source: any = {}) {
	        return new User(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.username = source["username"];
	        this.displayName = source["displayName"];
	        this.online = source["online"];
	        this.isAdmin = source["isAdmin"];
	        this.mustChangePassword = source["mustChangePassword"];
	        this.disabled = source["disabled"];
	        this.avatarVer = source["avatarVer"];
	    }
	}

}

