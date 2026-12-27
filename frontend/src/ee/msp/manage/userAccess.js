export const INTERNAL = "internal";
export const EXTERNAL = "external";
export const WAITING = "waiting";

export const loginsPossible = (logins) =>
	!["unsupported", "unlicensed"].includes(logins?.state);
