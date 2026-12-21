import { COMMUNITY_PLAN } from "./edition";

export const STANDARD_REQUESTS_PER_YEAR = 6;

const LOCKED = {
	open: false,
	perYear: null,
	unlimited: false,
	bestEffort: false,
};
const OPEN = { ...LOCKED, open: true };
const OPEN_UNLIMITED = { ...OPEN, unlimited: true };
const OPEN_YEARLY = { ...OPEN, perYear: STANDARD_REQUESTS_PER_YEAR };

export const supportAccess = (entitlements, supportTier) => {
	const plan = entitlements?.plan;
	if (entitlements?.cloud) {
		if (plan === "cloud_free") return { ...OPEN_YEARLY, bestEffort: true };
		return plan === "cloud_paid" ? OPEN_UNLIMITED : OPEN;
	}
	if (entitlements?.trial || plan === "trial") return LOCKED;
	if (plan === "msp" || supportTier === "priority") return OPEN_UNLIMITED;
	if (supportTier === "standard") return OPEN_YEARLY;
	return LOCKED;
};

export const supportAllowanceText = ({ perYear, unlimited, bestEffort }) => {
	if (unlimited) return "Your plan includes unlimited support requests.";
	if (perYear == null) return "Your plan includes support requests.";
	const allowance = `Your plan includes ${perYear} support requests a year`;
	return bestEffort
		? `${allowance}, answered on a best-effort basis.`
		: `${allowance}.`;
};

export const supportPlanLabel = (entitlements) =>
	!entitlements?.plan || entitlements.plan === COMMUNITY_PLAN
		? "See support plans"
		: "Add support";
