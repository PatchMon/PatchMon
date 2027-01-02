import { fetchWhenFree } from "../ee/msp/clientBusy";

const WS_STATUS_BATCH_SIZE = 200;

export const fetchWsStatusBatches = async (apiIds) => {
	const merged = {};
	for (let i = 0; i < apiIds.length; i += WS_STATUS_BATCH_SIZE) {
		const batch = apiIds.slice(i, i + WS_STATUS_BATCH_SIZE);
		const query = new URLSearchParams({ apiIds: batch.join(",") }).toString();
		const response = await fetchWhenFree(() =>
			fetch(`/api/v1/ws/status?${query}`, { credentials: "include" }),
		);
		if (!response.ok) {
			throw new Error("Failed to fetch WebSocket status");
		}
		const result = await response.json();
		if (result.data) {
			Object.assign(merged, result.data);
		}
	}
	return merged;
};
