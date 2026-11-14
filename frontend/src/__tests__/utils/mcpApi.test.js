import { describe, expect, it } from "vitest";
import { describeAuditEvent, describeScope } from "../../utils/mcpApi";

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
	});
});
