export const NO_START_TIME = "manual_start_unset";

export const offerImmediate = async (confirm, start, message) => {
	try {
		return await start();
	} catch (err) {
		const data = err?.response?.data;
		if (data?.code !== NO_START_TIME) throw err;
		const now = await confirm({
			title: "No start time set",
			subtitle: "The run has not started",
			message: message ?? `${data.error}.`,
			confirmLabel: "Run immediately",
			variant: "primary",
		});
		if (!now) return null;
		return start({ schedule_override: "immediate" });
	}
};
