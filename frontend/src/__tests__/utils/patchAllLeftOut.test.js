import { describe, expect, it } from "vitest";
import { hostStatusSentence } from "../../utils/hostStatusSentence";
import {
	chooseLeftOutPath,
	leftOutLines,
	onlyLeftOut,
	patchAllCount,
	patchAllCountText,
	patchAllHint,
} from "../../utils/patchAllLeftOut";

const plan = (over) => ({ updates: 0, apps: 0, left_out: {}, ...over });

describe("what Patch all leaves out", () => {
	it("says what is not included and how to install it", () => {
		const said = leftOutLines({
			not_patchable: 2,
			optional: 2,
			driver: 1,
			feature_upgrade: 1,
			store_app: 1,
		}).map(({ text, choose }) => [text, choose]);
		expect(said).toEqual([
			["1 driver update isn't included.", "Choose it with Patch selected."],
			[
				"2 optional updates aren't included.",
				"Choose them with Patch selected.",
			],
			["1 feature upgrade isn't included.", "Choose it with Patch selected."],
			[
				"1 Microsoft Store app update isn't included.",
				"Choose it with Patch selected.",
			],
			[
				"2 updates aren't included, because PatchMon cannot install them on this host.",
				null,
			],
		]);
		expect(leftOutLines(undefined)).toEqual([]);
		expect(chooseLeftOutPath("h1", "driver")).toBe(
			"/packages?host=h1&filter=outdated&select=driver",
		);
	});

	it("counts only what the chosen scope takes", () => {
		const p = plan({ updates: 4, apps: 2, left_out: { driver: 1 } });
		expect(patchAllCount(p)).toBe(6);
		expect(patchAllCount(p, { updates: false, apps: true })).toBe(2);
		expect(patchAllCountText(p)).toBe(
			"6 updates are waiting for it on this host now.",
		);
		expect(patchAllCountText(plan())).toBe(
			"Nothing on this host is waiting for it now.",
		);
	});

	it("names what is left only when Patch all has nothing to do", () => {
		expect(onlyLeftOut(plan({ apps: 1, left_out: { driver: 1 } }))).toBeNull();
		expect(onlyLeftOut(plan())).toBeNull();
		expect(onlyLeftOut(undefined)).toBeNull();
		expect(onlyLeftOut(plan({ left_out: { driver: 1, optional: 2 } }))).toEqual(
			{ count: 3, text: "1 driver update and 2 optional updates" },
		);
	});
});

describe("the status sentence of a host with only such updates", () => {
	const now = Date.parse("2027-01-01T10:00:00Z");
	const sentence = (host = {}, wsStatus = { connected: true }) =>
		hostStatusSentence({
			host: {
				friendly_name: "win-01",
				status: "active",
				last_update: new Date(now - 60_000).toISOString(),
				updatesCount: 1,
				patch_all: plan({ left_out: { optional: 1 } }),
				...host,
			},
			wsStatus,
			now,
		});

	it("says that it is up to date with Patch all", () => {
		expect(sentence()).toBe(
			"win-01 is online and up to date with Patch all; 1 optional update is left.",
		);
		expect(sentence({ needs_reboot: true })).toBe(
			"win-01 is online and up to date with Patch all; 1 optional update is left and it needs a reboot.",
		);
	});

	it("names a security update that Patch all leaves out", () => {
		const hint =
			"Patch all installs none of the waiting updates; 1 is a security update. Choose it with Patch selected.";
		expect(sentence({ securityUpdatesCount: 1 })).toBe(
			`win-01 is online. ${hint}`,
		);
		expect(sentence({ securityUpdatesCount: 1, needs_reboot: true })).toBe(
			`win-01 is online; it needs a reboot. ${hint}`,
		);
		expect(patchAllHint(plan({ left_out: { not_patchable: 2 } }), 2)).toBe(
			"Patch all installs none of the waiting updates; 2 are security updates.",
		);
	});

	it("does not call an offline host up to date", () => {
		for (const securityUpdatesCount of [0, 1]) {
			expect(
				sentence({ securityUpdatesCount }, { connected: false }),
			).not.toMatch(/up to date|Patch all/);
		}
	});

	it("keeps the usual words when Patch all has work", () => {
		expect(
			sentence({
				updatesCount: 2,
				patch_all: plan({ updates: 1, left_out: { optional: 1 } }),
			}),
		).toBe("win-01 is online; 2 non-security updates are waiting.");
	});
});
