const UNITS = ["bytes", "KB", "MB", "GB", "TB"];

export const formatBytes = (bytes) => {
	if (!Number.isFinite(bytes) || bytes < 0) return null;
	const unit = Math.min(
		UNITS.length - 1,
		bytes < 1 ? 0 : Math.floor(Math.log(bytes) / Math.log(1024)),
	);
	const value = bytes / 1024 ** unit;
	return `${value.toLocaleString("en-GB", { maximumFractionDigits: value < 10 && unit > 0 ? 1 : 0 })} ${UNITS[unit]}`;
};
