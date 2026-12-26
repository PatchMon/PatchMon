export const memoryStorage = () => {
	const items = new Map();
	return {
		get length() {
			return items.size;
		},
		key: (i) => [...items.keys()][i] ?? null,
		getItem: (key) => items.get(String(key)) ?? null,
		setItem: (key, value) => {
			items.set(String(key), String(value));
		},
		removeItem: (key) => {
			items.delete(String(key));
		},
		clear: () => items.clear(),
	};
};
