const CLIENT_ID = /^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$/;
const MCP_URL = /^https?:\/\/[A-Za-z0-9.:[\]-]+(\/[A-Za-z0-9._~/-]*)?$/;
const LOOPBACK_HOSTS = ["localhost", "127.0.0.1", "[::1]"];
const MAX_NAME_BYTES = 100;
const MAX_REDIRECT_URIS = 10;
const READ_SCOPES = ["hosts:read", "packages:read"];
const CLAUDE_CALLBACK = "https://claude.ai/api/mcp/auth_callback";

export const OTHER_APP = "other";

export const MCP_APPS = [
	{
		id: "claude-code",
		label: "Claude Code",
		clientId: "claude-code",
		redirectUris: ["http://localhost:8080/callback"],
		needs: "http://localhost:8080/callback",
	},
	{
		id: "claude",
		label: "Claude (claude.ai and desktop)",
		clientId: "claude",
		name: "Claude",
		redirectUris: [CLAUDE_CALLBACK],
		needs: CLAUDE_CALLBACK,
	},
	{
		id: "codex",
		label: "Codex",
		clientId: "codex",
		redirectUris: ["http://127.0.0.1:5555/callback"],
		needs: "http://127.0.0.1:5555/callback",
	},
	{
		id: "goose",
		label: "Goose",
		clientId: "goose",
		redirectUris: ["http://127.0.0.1:3334/oauth_callback"],
		needs: "http://127.0.0.1:3334/oauth_callback",
	},
	{
		id: "opencode",
		label: "OpenCode",
		clientId: "opencode",
		redirectUris: [
			"http://127.0.0.1:19876/callback",
			"http://127.0.0.1:19876/mcp/oauth/callback",
		],
		needs: "http://127.0.0.1:19876/callback",
	},
	{ id: OTHER_APP, label: "Other", clientId: "", name: "", redirectUris: [] },
];

export const findApp = (id) =>
	MCP_APPS.find((app) => app.id === id) ?? MCP_APPS.at(-1);

export const presetForm = (id) => {
	const app = findApp(id);
	return {
		id: app.clientId,
		name: app.name ?? app.label,
		uris: app.redirectUris.join("\n"),
	};
};

export const parseRedirectUris = (text) =>
	text
		.split(/\r?\n/)
		.map((line) => line.trim())
		.filter(Boolean);

const splitUri = (uri) => {
	const parts = /^([a-z][a-z0-9+.-]*):\/\/([^/?#]*)([^?#]*)/i.exec(uri);
	if (!parts) return null;
	const authority = /^(\[[^\]]*\]|[^:]*)(?::(.*))?$/.exec(parts[2]);
	return {
		scheme: parts[1].toLowerCase(),
		authority: parts[2],
		host: authority?.[1] ?? "",
		port: authority?.[2],
		path: parts[3],
	};
};

const parses = (uri) => {
	try {
		return Boolean(new URL(uri));
	} catch {
		return false;
	}
};

const redirectUriProblem = (uri) => {
	if (/\s/.test(uri))
		return `"${uri}" contains a space. Put each redirect URI on its own line.`;
	const parts = splitUri(uri);
	if (!parts?.host && !parts?.authority)
		return `"${uri}" is not a valid URL. Enter the full address, for example https://app.example.com/callback.`;
	if (parts.scheme !== "https" && parts.scheme !== "http")
		return `"${uri}" must start with https://, or with http:// for an address on the user's own computer.`;
	if (parts.authority.includes("@"))
		return `"${uri}" contains a user name or password. Remove everything between // and @.`;
	if (uri.includes("#"))
		return `"${uri}" contains a fragment. Remove the # and everything after it.`;
	if (uri.includes("?"))
		return `"${uri}" contains a query string. Remove the ? and everything after it.`;
	if (
		parts.port !== undefined &&
		(!/^\d+$/.test(parts.port) ||
			Number(parts.port) < 1 ||
			Number(parts.port) > 65535)
	)
		return `"${uri}" has an invalid port. Use a number from 1 to 65535, or remove the colon.`;
	if (!parses(uri) || /%(?![0-9a-f]{2})/i.test(uri))
		return `"${uri}" is not a valid URL. Check it for typing mistakes.`;
	if (parts.scheme === "http" && !LOOPBACK_HOSTS.includes(parts.host))
		return `"${uri}" must use https://. http:// is allowed only for localhost, 127.0.0.1 and [::1], in lower case.`;
	return null;
};

export const validateClient = ({ id, name, redirectUris }) => {
	const clientId = id.trim();
	const clientName = name.trim();
	if (!clientId) return "Enter a client ID.";
	if (!CLIENT_ID.test(clientId))
		return "The client ID can have up to 100 letters, digits, dots, dashes and underscores, and must start with a letter or digit.";
	if (!clientName) return "Enter a name.";
	if (new TextEncoder().encode(clientName).length > MAX_NAME_BYTES)
		return "Shorten the name. It can have up to 100 characters; accented letters and symbols count as two or more.";
	if (redirectUris.length === 0) return "Enter at least one redirect URI.";
	if (redirectUris.length > MAX_REDIRECT_URIS)
		return "Enter no more than 10 redirect URIs.";
	for (const uri of redirectUris) {
		const problem = redirectUriProblem(uri);
		if (problem) return problem;
	}
	return null;
};

const isLoopbackUri = (parts, host) =>
	parts?.scheme === "http" && parts.host === host;

const USABLE = {
	"claude-code": (parts) =>
		isLoopbackUri(parts, "localhost") && parts.path === "/callback",
	claude: (_parts, uri) => uri === CLAUDE_CALLBACK,
	codex: (parts) => isLoopbackUri(parts, "127.0.0.1"),
	goose: (parts) =>
		isLoopbackUri(parts, "127.0.0.1") && parts.path === "/oauth_callback",
	opencode: (parts) => isLoopbackUri(parts, "127.0.0.1") && Boolean(parts.port),
};

const usableUri = (appId, uris) =>
	(uris ?? []).find((uri) => USABLE[appId]?.(splitUri(uri), uri));

export const guessApp = (client) => {
	const uris = client.redirect_uris ?? [];
	const byId = MCP_APPS.find(
		(app) => app.clientId && app.clientId === client.id,
	);
	if (byId && usableUri(byId.id, uris)) return byId.id;
	if (uris.some((uri) => splitUri(uri)?.path === "/mcp/oauth/callback"))
		return usableUri("opencode", uris) ? "opencode" : OTHER_APP;
	return (
		["claude-code", "claude", "goose"].find((id) => usableUri(id, uris)) ??
		OTHER_APP
	);
};

export const hasSetupSteps = (client) => client.source !== "metadata_document";

const codexConfig = (id, url, uri, port) =>
	[
		"[mcp_servers.patchmon]",
		`url = "${url}"`,
		`scopes = [${READ_SCOPES.map((s) => `"${s}"`).join(", ")}]`,
		"",
		"[mcp_servers.patchmon.oauth]",
		`client_id = "${id}"`,
		`callback_url = ${JSON.stringify(uri)}`,
		port && `callback_port = ${port}`,
	]
		.filter((line) => line !== undefined)
		.join("\n");

const gooseConfig = (id, url) =>
	[
		"extensions:",
		"  patchmon:",
		"    name: patchmon",
		"    type: streamable_http",
		"    enabled: true",
		`    uri: "${url}"`,
		`    client_id: "${id}"`,
		`    scopes: [${READ_SCOPES.map((s) => `"${s}"`).join(", ")}]`,
		"    timeout: 300",
	].join("\n");

const openCodeConfig = (id, url, uri, port) =>
	JSON.stringify(
		{
			mcp: {
				servers: {
					patchmon: {
						type: "remote",
						url,
						oauth: {
							client_id: id,
							scope: READ_SCOPES.join(" "),
							callback_port: port,
							redirect_uri: uri,
						},
					},
				},
			},
		},
		null,
		2,
	);

const claudeCodeCommand = (id, url, port) =>
	[
		"claude mcp add --transport http",
		`--client-id ${id}`,
		port && `--callback-port ${port}`,
		"patchmon",
		url.includes("[") ? `"${url}"` : url,
	]
		.filter(Boolean)
		.join(" ");

export const buildSetup = (appId, client, mcpUrl) => {
	if (appId === OTHER_APP) return {};
	const uri = usableUri(appId, client.redirect_uris);
	if (!uri) return { problem: "redirect" };
	if (appId === "claude") return {};
	if (!CLIENT_ID.test(client.id) || !MCP_URL.test(mcpUrl))
		return { problem: "unsafe" };
	const { port: rawPort } = splitUri(uri);
	const port = rawPort ? Number(rawPort) : undefined;
	switch (appId) {
		case "claude-code":
			return { value: claudeCodeCommand(client.id, mcpUrl, port) };
		case "codex":
			return { value: codexConfig(client.id, mcpUrl, uri, port) };
		case "goose":
			return { value: gooseConfig(client.id, mcpUrl) };
		default:
			return { value: openCodeConfig(client.id, mcpUrl, uri, port) };
	}
};
