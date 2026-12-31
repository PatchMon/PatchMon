const EARLIER_DEFAULTS_ON = {
	totalHosts: 0,
	quickStats: 2,
	hostsNeedingReboot: 4,
	complianceStats: 9,
	osDistributionBar: 12,
	packageTrends: 13,
	patchingRecentRuns: 31,
	recentAlerts: 36,
};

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

	const placed = [];
	const late = [];
	const off = [];
	for (const card of defaultCardOrder(defaults)) {
		const row = rows.get(card.cardId);
		if (row) {
			placed.push({
				...card,
				enabled: row.enabled,
				order: row.order,
				col_span: clampSpan(row.col_span ?? row.colSpan),
			});
		} else if (Object.hasOwn(EARLIER_DEFAULTS_ON, card.cardId)) {
			late.push({
				...card,
				enabled: true,
				order: EARLIER_DEFAULTS_ON[card.cardId],
			});
		} else {
			off.push({ ...card, enabled: false });
		}
	}

	const cards = [...placed, ...late].sort(byOrder);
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
