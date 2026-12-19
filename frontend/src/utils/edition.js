export const PRO_EDITION = "pro";

const PRO_BADGE = {
	label: "PRO",
	title: "PatchMon PRO",
};

const CE_BADGE = {
	label: "CE",
	title: "PatchMon Community Edition",
};

export const editionBadge = (entitlements) => {
	if (!entitlements) return null;
	if (entitlements.label) {
		return {
			label: entitlements.label,
			title: `PatchMon ${entitlements.label}`,
		};
	}
	if (entitlements.cloud) {
		return { label: "Cloud", title: "PatchMon Cloud" };
	}
	return entitlements.edition === PRO_EDITION ? PRO_BADGE : CE_BADGE;
};
