import { COMMUNITY_PLAN } from "./edition";

const open = (text) => ({ open: true, text });
const locked = (text = null) => ({ open: false, text });

const PRIORITY = open(
	"Priority Support, unlimited tickets, 4-hour response in business hours",
);
const UNLIMITED = open("Unlimited support tickets");

const cloudAccess = (plan, tier) => {
	if (plan === "cloud_free") {
		return open("6 support tickets a year, best effort");
	}
	if (plan !== "cloud_paid") {
		return open("Support tickets are included in your plan");
	}
	if (tier === "priority") return PRIORITY;
	return tier === "standard"
		? open("Unlimited support tickets, 1 business day response")
		: UNLIMITED;
};

export const supportAccess = (
	{ cloud, plan, trial, mode } = {},
	tier = null,
) => {
	if (cloud) return cloudAccess(plan, tier);
	if (!trial && plan !== "trial") {
		if (tier === "priority") return PRIORITY;
		if (plan === "msp") return UNLIMITED;
		if (tier === "standard") {
			return open("Standard Support, 6 tickets a year");
		}
		if (mode === "offline" && !tier && plan && plan !== COMMUNITY_PLAN) {
			return {
				open: false,
				unknown: true,
				text: "Your support plan is not named in an offline licence file",
			};
		}
	}
	return locked(tier === "community" ? "Community support" : null);
};

export const supportPlanLabel = (entitlements) =>
	!entitlements?.plan || entitlements.plan === COMMUNITY_PLAN
		? "See support plans"
		: "Add support";
