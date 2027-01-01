import { describe, expect, it } from "vitest";
import {
	describeAuditEvent,
	describeScope,
	recentUnreachableClient,
} from "../../utils/mcpApi";

describe("describeScope", () => {
	it("labels every scope the server grants", () => {
		for (const scope of [
			"hosts:read",
			"packages:read",
			"repositories:read",
			"patching:read",
			"patching:write",
			"offline_access",
		]) {
			expect(describeScope(scope)).not.toBe(scope);
		}
		expect(describeScope("offline_access")).toBe("Stay connected");
	});

	it("shows unknown scopes as they are", () => {
		expect(describeScope("hosts:write")).toBe("hosts:write");
	});
});

describe("describeAuditEvent", () => {
	it("labels metadata invalidation", () => {
		expect(describeAuditEvent("client_metadata_invalid")).toBe(
			"Client metadata became invalid",
		);
		expect(describeAuditEvent("client_metadata_rejected")).toBe(
			"Client metadata rejected",
		);
		expect(describeAuditEvent("client_metadata_unreachable")).toBe(
			"Client metadata could not be fetched",
		);
	});

	it("labels a failed tool", () => {
		expect(describeAuditEvent("tool_failed")).toBe("Tool failed");
	});
});

describe("recentUnreachableClient", () => {
	const now = Date.parse("2026-12-31T12:00:00Z");
	const row = (event, at, client_id = "https://claude.ai/a") => ({
		event,
		at,
		client_id,
	});
	const failed = row("client_metadata_unreachable", "2026-12-31T10:00:00Z");

	it("finds a failure from the last day", () => {
		expect(recentUnreachableClient([failed], now)).toBe(failed);
	});

	it("ignores older failures and an empty log", () => {
		const old = row("client_metadata_unreachable", "2026-12-30T11:00:00Z");
		expect(recentUnreachableClient([old], now)).toBeNull();
		expect(recentUnreachableClient(undefined, now)).toBeNull();
	});

	it("ends once the same client was approved afterwards", () => {
		const at = "2026-12-31T11:00:00Z";
		expect(
			recentUnreachableClient([row("grant_created", at), failed], now),
		).toBeNull();
		expect(
			recentUnreachableClient([row("grant_created", at, "other"), failed], now),
		).toBe(failed);
	});

	it("ends once a client was registered by hand afterwards", () => {
		const registered = row(
			"client_created",
			"2026-12-31T11:00:00Z",
			"claude-code",
		);
		const later = row("client_metadata_unreachable", "2026-12-31T11:30:00Z");
		expect(recentUnreachableClient([registered, failed], now)).toBeNull();
		expect(recentUnreachableClient([later, registered, failed], now)).toBe(
			later,
		);
	});
});
