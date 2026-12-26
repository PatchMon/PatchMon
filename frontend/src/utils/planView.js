import { formatBillingDate } from "./accountLink";
import { editionText, planName } from "./edition";
import { humaniseIdentifier } from "./humanise";
import {
	daysText,
	formatLicenceDate,
	isInactiveState,
	isUsableState,
	termEndTime,
} from "./licenceDisplay";

const CYCLE_TEXT = { annual: "Billed annually", monthly: "Billed monthly" };

const cycleText = (cycle) =>
	Object.hasOwn(CYCLE_TEXT, cycle ?? "")
		? CYCLE_TEXT[cycle]
		: humaniseIdentifier(cycle);

const boughtPlan = (plan, date) => {
	const lines = [cycleText(plan.cycle)];
	if (plan.renews_on === null) {
		lines.push("Cancelled, will not renew", date && `End date: ${date}`);
	} else {
		const renews = formatBillingDate(plan.renews_on);
		lines.push(renews ? `Renews on ${renews}` : "Renewal date not available");
	}
	return { name: plan.name || "Name not available", lines };
};

const trialPlan = ({ cloud, entitlements, status, trialCanBuy }, end, date) => {
	const ended = end !== null && end <= Date.now();
	const running = isUsableState(entitlements.state) && !ended;
	const action = cloud ? "choose" : trialCanBuy ? "pro" : null;
	if (!running) {
		return {
			name: ended ? "Trial ended" : "Trial not active",
			lines: [ended && `Ended on ${date}`],
			action,
		};
	}
	const left = status?.days_left?.term;
	return {
		name: "Trial in progress",
		lines: [
			date &&
				(left == null
					? `Ends on ${date}`
					: `${daysText(left)} left, ends on ${date}`),
			cloud &&
				`${date ? "Then" : "After the trial:"} Cloud Free, unless you choose a plan.`,
		],
		action,
		inTrial: true,
	};
};

const heldPlan = ({ cloud, entitlements }, bought, end, date) => {
	const { plan, label } = entitlements;
	const name = label || planName(plan) || editionText(entitlements);
	if (plan === "cloud_free") return { name, lines: [], action: "add" };
	if (plan === "community") return { name, lines: [], action: "buy" };
	return {
		name,
		lines: [
			!cloud &&
				date &&
				`Licence term ${end <= Date.now() ? "ended" : "ends"} ${date}`,
		],
		action: cloud && bought === undefined ? "change" : null,
	};
};

// bought is undefined until the portal answers, and null when it has no paid plan: a paid licence is then managed by our team.
export const planView = (account, bought) => {
	const { entitlements, status, refused } = account;
	const licence = status?.licence;
	const end = termEndTime(licence);
	const date = end === null ? null : formatLicenceDate(end);
	const view = () => {
		if (bought) return { ...boughtPlan(bought, date), action: "change" };
		if (refused) {
			return {
				name:
					licence?.label ||
					planName(licence?.plan) ||
					editionText(entitlements),
				lines: [],
			};
		}
		if (entitlements.trial) return trialPlan(account, end, date);
		if (isInactiveState(entitlements.state)) {
			return {
				name: "Not active",
				lines: [
					end !== null && end <= Date.now()
						? `Licence term ended ${date}`
						: "Your licence is not active.",
				],
			};
		}
		return heldPlan(account, bought, end, date);
	};
	const { name, lines, action = null, inTrial = false } = view();
	return {
		name,
		lines: lines.filter(Boolean),
		action: refused ? null : action,
		inTrial,
	};
};
