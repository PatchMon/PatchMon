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

const PLAN_NAMES = {
	community: COMMUNITY_REGISTERED_LABEL,
	pro: "PRO",
	msp: "MSP",
	msp_client: "PRO",
	trial: "Trial",
	enterprise: "Enterprise",
	cloud_free: "Cloud Free",
	cloud_paid: "Cloud",
};

export const planName = (plan) =>
	Object.hasOwn(PLAN_NAMES, plan ?? "") ? PLAN_NAMES[plan] : plan;

export const licenceLabel = (label, plan) =>
	label || (plan === COMMUNITY_PLAN ? COMMUNITY_REGISTERED_LABEL : "");

export const managerName = (entitlements) => {
	const by = entitlements?.managed_by;
	return by ? by.name || by.host : null;
};

export const editionBadge = (entitlements) => {
	if (!entitlements) return null;
	const manager = managerName(entitlements);
	if (manager) {
		const managed = `Managed by ${manager}`;
		return { label: managed, title: managed, community: false };
	}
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

export const editionText = (entitlements) => {
	const label = editionBadge(entitlements)?.label ?? "";
	return label &&
		entitlements.trial &&
		!managerName(entitlements) &&
		!/trial/i.test(label)
		? `${label} trial`
		: label;
};
