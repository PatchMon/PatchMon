import { describe, expect, it } from "vitest";
import {
	buildSetup,
	guessApp,
	MCP_APPS,
	parseRedirectUris,
	presetForm,
	validateClient,
} from "../../utils/mcpClientSetup";

const URL_ = "https://pm.example/mcp";
const presetClient = (appId) => {
	const form = presetForm(appId);
	return {
		id: form.id,
		name: form.name,
		redirect_uris: parseRedirectUris(form.uris),
	};
};
const PRESETS = MCP_APPS.filter((app) => app.id !== "other").map((a) => a.id);

describe("presets", () => {
	it.each(PRESETS)("%s is valid, recognised and has steps", (appId) => {
		const client = presetClient(appId);
		expect(
			validateClient({ ...client, redirectUris: client.redirect_uris }),
		).toBeNull();
		expect(guessApp(client)).toBe(appId);
		expect(buildSetup(appId, client, URL_).problem).toBeUndefined();
	});

	it("leaves the fields empty for another application", () => {
		expect(presetForm("other")).toEqual({ id: "", name: "", uris: "" });
	});
});

describe("guessApp", () => {
	it.each([
		["inhouse-bot", "http://localhost:3000/callback"],
		["codex", "http://localhost:3000/callback"],
		["opencode", "http://localhost:3000/callback"],
		["inhouse-bot", "https://claude.ai/api/mcp/auth_callback"],
		["claude-code", "https://a.example/cb"],
		["", ""],
	])("opens %s with %s on Other", (id, uri) => {
		expect(guessApp({ id, redirect_uris: [uri] })).toBe("other");
	});
});

describe("validateClient redirect URIs", () => {
	const check = (uri) =>
		validateClient({ id: "a", name: "A", redirectUris: [uri] });

	it.each([
		"https://app.example/callback",
		"https://app.example:8443/cb",
		"HTTPS://app.example/cb",
		"http://localhost/callback",
		"http://127.0.0.1:3118/callback",
		"http://[::1]:3118/callback",
	])("accepts %s", (uri) => {
		expect(check(uri)).toBeNull();
	});

	it.each([
		["not-a-url", "is not a valid URL"],
		["https:app.example/cb", "is not a valid URL"],
		["https:///cb", "is not a valid URL"],
		["https://a.example/%zz", "is not a valid URL"],
		["https://a.example/cb https://b.example/cb", "on its own line"],
		["ftp://a.example/cb", "must start with https://"],
		["myapp://callback", "must start with https://"],
		["http://a.example/cb", "must use https://"],
		["http://127.0.0.1.evil.example/cb", "must use https://"],
		["http://LOCALHOST:80/cb", "must use https://"],
		["https://user:pw@a.example/cb", "user name or password"],
		["https://a.example/cb#x", "Remove the #"],
		["https://a.example/cb#", "Remove the #"],
		["https://a.example/cb?x=1", "Remove the ?"],
		["https://a.example/cb?", "Remove the ?"],
		["http://localhost:/cb", "invalid port"],
		["http://localhost:0/cb", "invalid port"],
		["http://localhost:65536/cb", "invalid port"],
	])("refuses %s", (uri, message) => {
		expect(check(uri)).toContain(message);
	});
});

describe("validateClient fields", () => {
	const redirectUris = ["https://a.example/cb"];

	it.each(["-a", ".a", "a b", "a;b", "$(id)", "a`b", "é", "a".repeat(101)])(
		"refuses the client ID %s",
		(id) => {
			expect(validateClient({ id, name: "A", redirectUris })).toContain(
				"must start with a letter or digit",
			);
		},
	);

	it("limits the name and the number of redirect URIs", () => {
		const name = "a".repeat(100);
		expect(validateClient({ id: "a", name, redirectUris })).toBeNull();
		expect(
			validateClient({ id: "a", name: "é".repeat(51), redirectUris }),
		).toContain("Shorten the name");
		expect(
			validateClient({
				id: "a",
				name,
				redirectUris: Array(11).fill(redirectUris[0]),
			}),
		).toContain("no more than 10");
	});
});

describe("buildSetup", () => {
	it("writes the Claude Code command for the saved client", () => {
		const client = {
			id: "team.claude_1",
			redirect_uris: ["https://a.example/cb", "http://localhost:9090/callback"],
		};
		expect(buildSetup("claude-code", client, URL_).value).toBe(
			"claude mcp add --transport http --client-id team.claude_1 --callback-port 9090 patchmon https://pm.example/mcp",
		);
	});

	it("leaves out the port when none is registered", () => {
		const client = { id: "cc", redirect_uris: ["http://localhost/callback"] };
		expect(buildSetup("claude-code", client, URL_).value).toBe(
			"claude mcp add --transport http --client-id cc patchmon https://pm.example/mcp",
		);
	});

	it("quotes an IPv6 address", () => {
		expect(
			buildSetup(
				"claude-code",
				presetClient("claude-code"),
				"https://[2001:db8::1]:8443/mcp",
			).value,
		).toMatch(/ patchmon "https:\/\/\[2001:db8::1\]:8443\/mcp"$/);
	});

	const configApps = PRESETS.filter((id) => id !== "claude");

	it.each(
		configApps.flatMap((appId) =>
			[
				"a; rm -rf ~",
				"$(id)",
				"`id`",
				"a'b",
				'a"b',
				"a\nb",
				"a&b",
				"a|b",
				"%PATH%",
				"-x",
				"{env:HOME}",
				"",
			].map((id) => [appId, id]),
		),
	)("%s refuses the client ID %j", (appId, id) => {
		const client = { ...presetClient(appId), id };
		expect(buildSetup(appId, client, URL_)).toEqual({
			problem: "client-id",
		});
	});

	it.each(["https://pm.example/mcp;id", "https://$(id)/mcp", "", undefined])(
		"refuses the MCP URL %s",
		(url) => {
			expect(
				buildSetup("claude-code", presetClient("claude-code"), url),
			).toEqual({ problem: "mcp-url" });
		},
	);

	it.each(
		configApps.flatMap((appId) =>
			[
				"{file:~/.ssh/id_rsa}",
				"{env:HOME}",
				'"',
				"'",
				"\n",
				"$HOME",
				"`id`",
				"\\",
				"%22",
			].map((text) => [appId, text]),
		),
	)("%s gives no settings with %j in any redirect URI", (appId, text) => {
		const client = presetClient(appId);
		const redirect_uris = [
			...client.redirect_uris,
			`http://127.0.0.1:19876/${text}`,
		];
		expect(buildSetup(appId, { ...client, redirect_uris }, URL_)).toEqual({
			problem: "redirect-characters",
		});
	});

	it.each(["{file:~/.ssh/id_rsa}", "{env:HOME}", '"', "a\nb"])(
		"gives no settings when the only redirect URI contains %j",
		(text) => {
			const redirect_uris = [`http://127.0.0.1:19876/${text}`];
			for (const appId of ["codex", "opencode"]) {
				expect(buildSetup(appId, { id: appId, redirect_uris }, URL_)).toEqual({
					problem: "redirect-characters",
				});
			}
		},
	);

	it("allows an underscore in the host of the MCP URL", () => {
		expect(
			buildSetup(
				"claude-code",
				presetClient("claude-code"),
				"https://patch_mon.example/mcp",
			).value,
		).toMatch(/ patchmon https:\/\/patch_mon\.example\/mcp$/);
	});

	it("says when the redirect URIs do not suit the application", () => {
		const client = { id: "a", redirect_uris: ["https://a.example/cb"] };
		for (const appId of PRESETS) {
			expect(buildSetup(appId, client, URL_)).toEqual({ problem: "redirect" });
		}
		expect(guessApp(client)).toBe("other");
	});

	it("writes settings for Codex, Goose and OpenCode", () => {
		expect(buildSetup("codex", presetClient("codex"), URL_).value).toBe(
			`[mcp_servers.patchmon]
url = "https://pm.example/mcp"
scopes = ["hosts:read", "packages:read"]

[mcp_servers.patchmon.oauth]
client_id = "codex"
callback_url = "http://127.0.0.1:5555/callback"
callback_port = 5555`,
		);
		const goose = buildSetup("goose", presetClient("goose"), URL_).value;
		expect(goose).toContain('    uri: "https://pm.example/mcp"');
		expect(goose).toContain('    client_id: "goose"');
		expect(
			JSON.parse(buildSetup("opencode", presetClient("opencode"), URL_).value)
				.mcp.servers.patchmon,
		).toEqual({
			type: "remote",
			url: URL_,
			oauth: {
				client_id: "opencode",
				scope: "hosts:read packages:read",
				callback_port: 19876,
				redirect_uri: "http://127.0.0.1:19876/callback",
			},
		});
	});
});
