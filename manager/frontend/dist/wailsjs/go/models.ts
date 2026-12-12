export namespace ops {
	
	export class InstallOptions {
	    port: number;
	    createAdmin: boolean;
	    adminUser: string;
	    adminName: string;
	    adminPass: string;
	    importCSV: boolean;
	    noSleep: boolean;
	
	    static createFrom(source: any = {}) {
	        return new InstallOptions(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.port = source["port"];
	        this.createAdmin = source["createAdmin"];
	        this.adminUser = source["adminUser"];
	        this.adminName = source["adminName"];
	        this.adminPass = source["adminPass"];
	        this.importCSV = source["importCSV"];
	        this.noSleep = source["noSleep"];
	    }
	}
	export class Status {
	    installed: boolean;
	    hasData: boolean;
	    running: boolean;
	    autostart: boolean;
	    port: number;
	    addresses: string[];
	    fingerprint: string;
	    dir: string;
	    packageExe: boolean;
	    fromInstall: boolean;
	    csvRows: number;
	    taskState: string;
	    unsupportedOS: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Status(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.installed = source["installed"];
	        this.hasData = source["hasData"];
	        this.running = source["running"];
	        this.autostart = source["autostart"];
	        this.port = source["port"];
	        this.addresses = source["addresses"];
	        this.fingerprint = source["fingerprint"];
	        this.dir = source["dir"];
	        this.packageExe = source["packageExe"];
	        this.fromInstall = source["fromInstall"];
	        this.csvRows = source["csvRows"];
	        this.taskState = source["taskState"];
	        this.unsupportedOS = source["unsupportedOS"];
	    }
	}

}

