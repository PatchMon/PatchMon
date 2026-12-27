import { formatDate } from "../../../utils/api";

// The server sends maintenance_window only to a client that has to keep to one.
export const windowClosedText = ({ maintenance_window: window }) => {
	if (!window || window.open) return null;
	return window.opens_at
		? `The maintenance window of this host is closed. It opens ${formatDate(window.opens_at)}.`
		: "The maintenance window of this host is closed. Ask your provider when it opens.";
};

export const windowEndText = (
	{ maintenance_window: window },
	{ rebootAfter = false } = {},
) => {
	if (!window?.open) return null;
	const text = `It has to start before the maintenance window ends, ${formatDate(window.closes_at)}.`;
	return rebootAfter
		? `${text} The reboot after it can come later than that.`
		: text;
};
