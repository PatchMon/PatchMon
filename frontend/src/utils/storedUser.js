export const userIdIn = (json) => {
	try {
		return JSON.parse(json)?.id ?? null;
	} catch {
		return null;
	}
};

// Every tab shares this value, so it names whoever signed in last in this browser.
export const storedUserId = () => {
	try {
		return userIdIn(localStorage.getItem("user"));
	} catch {
		return null;
	}
};
