import { describe, expect, it } from "vitest";
import {
	cardsToSave,
	EARLIER_DEFAULTS,
	mergeCards,
} from "../../components/dashboard/mergeCards";

const DEFAULTS = [
	["favouriteHosts", true],
	["totalHosts", true],
	["hostsNotReporting", true],
	["hostsNeedingUpdates", true],
	["securityUpdates", true],
	["hostsNeedingReboot", true],
	["inventory", true],
	["serverStatus", true],
	["packageTrends", true],
	["patchingRecentRuns", true],
	["recentAlerts", true],
	["quickStats", false],
	["osDistributionBar", false],
].map(([cardId, enabled], order) => ({ cardId, enabled, order, col_span: 1 }));

const PILLS = [
	"totalHosts",
	"hostsNotReporting",
	"hostsNeedingUpdates",
	"securityUpdates",
	"hostsNeedingReboot",
	"quickStats",
];
const typeOf = (id) =>
	id === "favouriteHosts"
		? "fullwidth"
		: PILLS.includes(id)
			? "stats"
			: "charts";

const merge = (saved, hasFavourites = false) =>
	mergeCards(DEFAULTS, saved, { hasFavourites, typeOf });
const shown = (cards) => cards.filter((c) => c.enabled).map((c) => c.cardId);

const SAVED = [
	{ card_id: "totalHosts", enabled: true, order: 0, col_span: 1 },
	{ card_id: "hostsNeedingReboot", enabled: true, order: 4, col_span: 1 },
	{ card_id: "packageTrends", enabled: true, order: 13, col_span: 2 },
];

describe("mergeCards", () => {
	it("uses the defaults without a saved layout", () => {
		expect(merge([])).toEqual(DEFAULTS);
		expect(merge(undefined)).toEqual(DEFAULTS);
	});

	it("fills missing rows from the earlier defaults, in their earlier places", () => {
		expect(shown(merge(SAVED))).toEqual([
			"totalHosts",
			"quickStats",
			"hostsNeedingReboot",
			"osDistributionBar",
			"packageTrends",
			"patchingRecentRuns",
			"recentAlerts",
		]);
	});

	it("keeps what a saved row says", () => {
		const saved = [
			...SAVED,
			{ card_id: "quickStats", enabled: false, order: 2, col_span: 2 },
			{ card_id: "inventory", enabled: true, order: 40, col_span: 3 },
		];
		const cards = merge(saved);
		expect(shown(cards)).not.toContain("quickStats");
		expect(shown(cards).at(-1)).toBe("inventory");
		expect(cards.find((c) => c.cardId === "inventory").col_span).toBe(3);
	});

	it("turns favourites on in first place, and a saved off wins", () => {
		expect(shown(merge(SAVED, true))[0]).toBe("favouriteHosts");
		const off = { card_id: "favouriteHosts", enabled: false, order: 0 };
		expect(shown(merge([...SAVED, off], true))).not.toContain("favouriteHosts");
	});

	it("puts a new pill next to the pills, so switching it on keeps one row", () => {
		const ids = merge(SAVED).map((c) => c.cardId);
		expect(ids.indexOf("hostsNotReporting")).toBeLessThan(
			ids.indexOf("osDistributionBar"),
		);
	});
});

describe("saved layouts from before the new cards", () => {
	const NEW = [
		"favouriteHosts",
		"hostsNotReporting",
		"inventory",
		"serverStatus",
	];
	const earlier = [...EARLIER_DEFAULTS].map(([cardId, card]) => ({
		cardId,
		...card,
	}));
	const defaults = [...NEW, ...[...EARLIER_DEFAULTS.keys()].reverse()].map(
		(cardId, order) => ({ cardId, order, enabled: true, col_span: 3 }),
	);
	const earlierMerge = (saved) =>
		earlier
			.map((card) => {
				const row = saved.find((r) => r.card_id === card.cardId);
				return {
					cardId: card.cardId,
					enabled: row ? row.enabled : card.enabled,
					order: row ? row.order : card.order,
					col_span: row ? row.col_span : card.col_span,
				};
			})
			.sort((a, b) => a.order - b.order);
	const picture = (cards) =>
		cards
			.filter((c) => !NEW.includes(c.cardId))
			.map((c) => `${c.cardId} ${c.enabled} ${c.col_span}`);
	let seed = 7;
	const random = (n) => {
		seed = (seed * 48271) % 2147483647;
		return seed % n;
	};

	it.each([
		["with every row", 0, 1000],
		["with missing rows", 3, 1000],
		["with tied orders", 0, 6],
		["with missing rows and tied orders", 3, 6],
	])("keeps every card in its place %s", (_name, gaps, orders) => {
		for (let i = 0; i < 300; i++) {
			const saved = earlier
				.filter(() => gaps === 0 || random(gaps) > 0)
				.map((card) => ({
					card_id: card.cardId,
					enabled: random(2) === 0,
					order: random(orders),
					col_span: 1 + random(3),
				}));
			if (saved.length === 0) continue;
			expect(
				picture(mergeCards(defaults, saved, { hasFavourites: false, typeOf })),
			).toEqual(picture(earlierMerge(saved)));
		}
	});
});

describe("cardsToSave", () => {
	const ids = (cards, saved, hasFavourites) =>
		cardsToSave(cards, saved, hasFavourites).map((c) => c.cardId);

	it("saves favourites as off only when the user chose that", () => {
		expect(ids(merge(SAVED), SAVED, false)).not.toContain("favouriteHosts");
		const hidden = merge(SAVED, true).map((c) => ({ ...c, enabled: false }));
		expect(ids(hidden, SAVED, true)).toContain("favouriteHosts");
		expect(ids(hidden, [], false)).toContain("favouriteHosts");
	});
});
