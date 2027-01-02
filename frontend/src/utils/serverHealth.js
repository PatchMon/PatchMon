const HEALTH_URL = `${(import.meta.env.VITE_API_URL || "/api/v1").replace(/\/api\/v1\/?$/, "")}/health?format=json`;

const state = (value) =>
	value === "ok" || value === "unhealthy" ? value : "unknown";

export const readServerHealth = async () => {
	try {
		const response = await fetch(HEALTH_URL, {
			headers: { Accept: "application/json" },
			cache: "no-store",
			signal: AbortSignal.timeout?.(10 * 1000),
		});
		const body = await response.json();
		return { database: state(body?.database), redis: state(body?.redis) };
	} catch {
		return { database: "unknown", redis: "unknown" };
	}
};
