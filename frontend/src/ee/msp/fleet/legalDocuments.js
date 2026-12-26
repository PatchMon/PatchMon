const FILE = "./legal/enterprise-licence.txt";

const files = import.meta.glob("./legal/enterprise-licence.txt", {
	query: "?raw",
	import: "default",
});

export const ENTERPRISE_LICENCE = { load: files[FILE] ?? null, url: null };

export const PRIVACY_POLICY_URL = "https://patchmon.net/legal/privacy-policy";
