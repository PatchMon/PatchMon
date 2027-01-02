import {
	Bug,
	Gauge,
	History,
	Server,
	ShieldAlert,
	Siren,
	Wrench,
} from "lucide-react";
import CountUp from "../../components/glass/CountUp";
import PageStats from "../../components/layout/PageStats";
import PlusTip from "../../components/ui/PlusTip";
import StatPill from "../../components/ui/StatPill";
import { riskTip } from "./limitTips";
import { atLeast, LOWER_LIMIT_TEXT, riskMeta } from "./vulnUtils";

const VulnStats = ({ summary, goTo }) => {
	if (!summary) return null;
	const totals = summary.totals || {};
	const risk = Math.round(Number(summary.risk?.score) || 0);
	const rm = riskMeta(risk);
	const more = Boolean(summary.counts_incomplete);
	const open = (label, n, suffix) => ({
		label,
		value: <CountUp value={n ?? 0} />,
		suffix,
		...(more && {
			tip: <PlusTip number={atLeast(n)} text={LOWER_LIMIT_TEXT} />,
			name: [`${label}: at least ${atLeast(n)}`, suffix]
				.filter(Boolean)
				.join(", "),
		}),
	});
	return (
		<PageStats count={6}>
			<StatPill
				icon={Gauge}
				iconClass={rm.text}
				label="Risk score"
				short="Risk"
				value={<CountUp value={risk} />}
				valueClass={rm.text}
				suffix="of 100"
				{...(more && riskTip(risk))}
				onClick={() => goTo("hosts")}
			/>
			<StatPill
				icon={Bug}
				iconClass="text-primary-600"
				{...open(
					"Open CVEs",
					totals.cves,
					totals.unconfirmed
						? `${atLeast(totals.unconfirmed)} unconfirmed`
						: undefined,
				)}
				short="CVEs"
				onClick={() => goTo("cves")}
			/>
			<StatPill
				icon={ShieldAlert}
				iconClass="text-danger-600"
				{...open(
					"Critical",
					totals.critical,
					totals.high ? `${atLeast(totals.high, more)} high` : undefined,
				)}
				onClick={() => goTo("cves", { severity: "critical" })}
			/>
			<StatPill
				icon={Siren}
				iconClass="text-danger-700"
				{...open("Known exploited", totals.kev)}
				short="KEV"
				onClick={() => goTo("cves", { kev: "1" })}
			/>
			<StatPill
				icon={Wrench}
				iconClass="text-success-600"
				{...open(
					"Fix available",
					totals.fixable,
					[
						totals.not_offered &&
							`${atLeast(totals.not_offered, more)} fix not in your repositories`,
						totals.no_fix && `${atLeast(totals.no_fix, more)} no fix yet`,
					]
						.filter(Boolean)
						.join(", ") || undefined,
				)}
				short="Fixable"
				onClick={() => goTo("cves", { status: "fixable" })}
			/>
			<StatPill
				icon={totals.hosts_incomplete ? History : Server}
				iconClass={
					totals.hosts_incomplete
						? "text-warning-600 dark:text-warning-400"
						: "text-secondary-600"
				}
				label="Hosts scanned"
				short="Hosts"
				value={
					<CountUp
						value={`${totals.hosts_scanned ?? 0}/${totals.hosts_total ?? 0}`}
					/>
				}
				suffix={
					[
						totals.hosts_not_checked &&
							`${totals.hosts_not_checked.toLocaleString("en-GB")} not checked`,
						totals.hosts_incomplete &&
							`${totals.hosts_incomplete.toLocaleString("en-GB")} incomplete`,
					]
						.filter(Boolean)
						.join(", ") || undefined
				}
				onClick={() => goTo("scans")}
			/>
		</PageStats>
	);
};

export default VulnStats;
