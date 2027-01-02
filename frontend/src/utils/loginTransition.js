const KEY = "pm:enter-shell";

export const LOGIN_EXIT_MS = 220;

export const markShellEntrance = () => {
	try {
		sessionStorage.setItem(KEY, "1");
	} catch {
		// storage can be blocked; the entrance is cosmetic
	}
};

export const consumeShellEntrance = () => {
	try {
		return sessionStorage.getItem(KEY) === "1";
	} catch {
		return false;
	}
};

export const clearShellEntrance = () => {
	try {
		sessionStorage.removeItem(KEY);
	} catch {
		// see markShellEntrance
	}
};
