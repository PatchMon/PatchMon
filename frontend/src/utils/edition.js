export const PRO_EDITION = "pro";
export const COMMUNITY_PLAN = "community";
export const COMMUNITY_REGISTERED_LABEL = "Community Registered";

const PRO_BADGE = {
	label: "PRO",
	title: "PatchMon PRO",
};

const COMMUNITY_BADGE = {
	label: "Community",
	title: "PatchMon Community",
};

export const licenceLabel = (label, plan) =>
	label || (plan === COMMUNITY_PLAN ? COMMUNITY_REGISTERED_LABEL : "");

export const editionBadge = (entitlements) => {
	if (!entitlements) return null;
	const label = licenceLabel(entitlements.label, entitlements.plan);
	if (label) {
		return { label, title: `PatchMon ${label}` };
	}
	if (entitlements.cloud) {
		return { label: "Cloud", title: "PatchMon Cloud" };
	}
	return entitlements.edition === PRO_EDITION ? PRO_BADGE : COMMUNITY_BADGE;
};
