export const PRO_EDITION = "pro";
export const COMMUNITY_PLAN = "community";
export const COMMUNITY_REGISTERED_LABEL = "Community Registered";
const COMMUNITY_LABEL = "Community";

const PRO_BADGE = {
	label: "PRO",
	title: "PatchMon PRO",
	community: false,
};

const COMMUNITY_BADGE = {
	label: COMMUNITY_LABEL,
	title: "PatchMon Community",
	community: true,
};

export const licenceLabel = (label, plan) =>
	label || (plan === COMMUNITY_PLAN ? COMMUNITY_REGISTERED_LABEL : "");

export const editionBadge = (entitlements) => {
	if (!entitlements) return null;
	const community = !entitlements.cloud && entitlements.plan === COMMUNITY_PLAN;
	const label = entitlements.cloud
		? entitlements.label
		: licenceLabel(entitlements.label, entitlements.plan);
	if (label) {
		return { label, title: `PatchMon ${label}`, community };
	}
	if (entitlements.cloud) {
		return { label: "Cloud", title: "PatchMon Cloud", community: false };
	}
	return entitlements.edition === PRO_EDITION ? PRO_BADGE : COMMUNITY_BADGE;
};
