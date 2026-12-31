export const EARLIER_DEFAULTS = new Map(
	[
		["totalHosts", 0, true, 1],
		["upToDateHosts", 1, false, 1],
		["quickStats", 2, true, 2],
		["hostsNeedingUpdates", 3, false, 1],
		["hostsNeedingReboot", 4, true, 1],
		["totalOutdatedPackages", 5, false, 1],
		["securityUpdates", 6, false, 1],
		["totalUsers", 7, false, 1],
		["totalHostGroups", 8, false, 1],
		["complianceStats", 9, true, 1],
		["totalRepos", 10, false, 1],
		["updateStatus", 11, false, 1],
		["osDistributionBar", 12, true, 1],
		["packageTrends", 13, true, 2],
		["complianceHostStatus", 14, false, 1],
		["complianceActiveBenchmarkScans", 15, false, 1],
		["recentCollection", 16, false, 1],
		["recentUsers", 17, false, 1],
		["complianceFailuresBySeverity", 18, false, 1],
		["osDistributionDoughnut", 19, false, 1],
		["complianceOpenSCAPDistribution", 20, false, 2],
		["packagePriority", 21, false, 1],
		["complianceProfilesInUse", 22, false, 1],
		["complianceLastScanAge", 23, false, 1],
		["osDistribution", 24, false, 1],
		["patchingRunStatus", 26, false, 1],
		["patchingRunOutcomesDoughnut", 27, false, 1],
		["patchingPendingApproval", 28, false, 1],
		["patchingRunsByType", 29, false, 1],
		["patchingActivePolicies", 30, false, 1],
		["patchingRecentRuns", 31, true, 1],
		["alertStatusBoxes", 32, false, 1],
		["alertSeverityDoughnut", 33, false, 1],
		["alertVolumeTrend", 34, false, 2],
		["alertsByType", 35, false, 1],
		["recentAlerts", 36, true, 1],
		["alertResponderWorkload", 37, false, 1],
		["deliveryByDestination", 38, false, 2],
	].map(([cardId, order, enabled, col_span], position) => [
		cardId,
		{ order, enabled, col_span, position },
	]),
);

const FAVOURITES = "favouriteHosts";

const clampSpan = (span) => Math.min(3, Math.max(1, Number(span ?? 1)));

const byOrder = (a, b) => a.order - b.order;

const savedRows = (saved) =>
	new Map((saved ?? []).map((row) => [row.cardId ?? row.card_id, row]));

export const defaultCardOrder = (defaults) =>
	defaults
		.map((card) => ({ ...card, col_span: clampSpan(card.col_span) }))
		.sort(byOrder);

export const mergeCards = (defaults, saved, { hasFavourites, typeOf }) => {
	const rows = savedRows(saved);
	if (rows.size === 0) return defaultCardOrder(defaults);

	const cards = [];
	const off = [];
	for (const card of defaultCardOrder(defaults)) {
		const row = rows.get(card.cardId);
		const earlier = EARLIER_DEFAULTS.get(card.cardId);
		if (!row && !earlier) {
			off.push({ ...card, enabled: false });
			continue;
		}
		cards.push({
			...card,
			enabled: row ? row.enabled : earlier.enabled,
			order: row ? row.order : earlier.order,
			col_span: clampSpan(
				row ? (row.col_span ?? row.colSpan) : earlier.col_span,
			),
		});
	}

	const position = (card) =>
		EARLIER_DEFAULTS.get(card.cardId)?.position ?? EARLIER_DEFAULTS.size;
	cards.sort((a, b) => a.order - b.order || position(a) - position(b));
	for (const card of off) {
		if (card.cardId === FAVOURITES) {
			cards.unshift({ ...card, enabled: hasFavourites });
			continue;
		}
		const type = typeOf(card.cardId);
		const last = cards
			.map((c) => c.enabled && typeOf(c.cardId) === type)
			.lastIndexOf(true);
		cards.splice(last < 0 ? cards.length : last + 1, 0, card);
	}
	return cards.map((card, order) => ({ ...card, order }));
};

export const cardsToSave = (cards, saved, hasFavourites) => {
	const rows = savedRows(saved);
	const followsFavourites =
		rows.size > 0 && !rows.has(FAVOURITES) && !hasFavourites;
	return cards
		.filter(
			(card) =>
				!(followsFavourites && card.cardId === FAVOURITES && !card.enabled),
		)
		.map((card) => ({
			cardId: card.cardId,
			enabled: card.enabled,
			order: Number(card.order),
			col_span: clampSpan(card.col_span),
		}));
};
