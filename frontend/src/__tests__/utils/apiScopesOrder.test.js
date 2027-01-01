import { describe, expect, it } from "vitest";
import { describeScopes, orderedScopes } from "../../utils/apiScopes";

const catalogue = [
	{
		key: "host",
		label: "Hosts",
		actions: [
			{ key: "get", label: "Read" },
			{ key: "delete", label: "Delete" },
		],
	},
	{ key: "package", label: "Packages", actions: [{ key: "get" }] },
	{ key: "alert", label: "Alerts", actions: [{ key: "get" }] },
];

const stored = {
	old: ["thing"],
	alert: ["get"],
	package: ["get"],
	host: ["delete", "get"],
};

describe("the order of a credential's scopes", () => {
	it("is the order of the form, with unknown ones last", () => {
		expect(orderedScopes(stored, catalogue)).toEqual([
			["host", ["get", "delete"]],
			["package", ["get"]],
			["alert", ["get"]],
			["old", ["thing"]],
		]);
		expect(stored.host).toEqual(["delete", "get"]);
		expect(describeScopes(stored, catalogue).used.map((u) => u.key)).toEqual([
			"host",
			"package",
			"alert",
		]);
	});

	it("keeps the stored order until the form's list is there", () => {
		expect(orderedScopes(stored, undefined).map(([key]) => key)).toEqual([
			"old",
			"alert",
			"package",
			"host",
		]);
		expect(orderedScopes(null, catalogue)).toEqual([]);
	});
});
