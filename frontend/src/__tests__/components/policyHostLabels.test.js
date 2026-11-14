import { describe, expect, it } from "vitest";
import { viaText } from "../../components/policies/AssignmentsPanel";
import { winningText } from "../../components/policies/HostOverrides";

describe("policy host labels", () => {
	it("explains why a host follows a policy", () => {
		expect(viaText({ via: "group", group_name: "Web" })).toBe("Group Web");
		expect(viaText({ via: "host" })).toBe("Assigned to the host");
		expect(viaText({ via: "default" })).toBe("Default policy");
	});

	it("names the winning policy", () => {
		expect(
			winningText({
				id: "p1",
				name: "Weekly",
				via: "group",
				group_name: "Web",
			}),
		).toBe("Follows Weekly through group Web");
		expect(winningText({ id: "p2", name: "Pinned", via: "host" })).toBe(
			"Follows Pinned, assigned to this host",
		);
		expect(winningText({ id: "d", name: "Default", via: "default" })).toBe(
			"Follows Default, the Default policy",
		);
	});
});
