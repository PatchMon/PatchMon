export const cardName = (cardId) =>
	cardId
		.replace(/([a-z])([A-Z])/g, "$1 $2")
		.replace(/^./, (c) => c.toUpperCase());

export const groupCardsByType = (cards, typeOf) => {
	const groups = [];
	const seen = {};
	for (const card of cards) {
		const type = typeOf(card.cardId);
		if (groups.at(-1)?.type === type) {
			groups.at(-1).cards.push(card);
			continue;
		}
		seen[type] = (seen[type] ?? 0) + 1;
		groups.push({ key: `${type}-${seen[type]}`, type, cards: [card] });
	}
	return groups;
};
