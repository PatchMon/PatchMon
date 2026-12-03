export const humaniseIdentifier = (value) => {
	if (!value) return "";
	const words = String(value).replace(/_+/g, " ").trim();
	return words.charAt(0).toUpperCase() + words.slice(1);
};
