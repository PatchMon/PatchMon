const pad = (n) => String(n).padStart(2, "0");

export const toLocalInputValue = (date) =>
	`${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`;
