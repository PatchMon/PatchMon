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
import StatPill from "../../components/ui/StatPill";
import { riskMeta } from "./vulnUtils";

const VulnStats = ({ summary, goTo }) => {
	if (!summary) return null;
	const totals = summary.totals || {};
	const risk = Math.round(Number(summary.risk?.score) || 0);
	const rm = riskMeta(risk);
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
				onClick={() => goTo("hosts")}
			/>
			<StatPill
				icon={Bug}
				iconClass="text-primary-600"
				label="Open CVEs"
				short="CVEs"
				value={<CountUp value={totals.cves ?? 0} />}
				suffix={
					totals.unconfirmed
						? `+${totals.unconfirmed.toLocaleString("en-GB")} unconfirmed`
						: undefined
				}
				onClick={() => goTo("cves")}
			/>
			<StatPill
				icon={ShieldAlert}
				iconClass="text-danger-600"
				label="Critical"
				value={<CountUp value={totals.critical ?? 0} />}
				suffix={totals.high ? `${totals.high} high` : undefined}
				onClick={() => goTo("cves", { severity: "critical" })}
			/>
			<StatPill
				icon={Siren}
				iconClass="text-danger-700"
				label="Known exploited"
				short="KEV"
				value={<CountUp value={totals.kev ?? 0} />}
				onClick={() => goTo("cves", { kev: "1" })}
			/>
			<StatPill
				icon={Wrench}
				iconClass="text-success-600"
				label="Fix available"
				short="Fixable"
				value={<CountUp value={totals.fixable ?? 0} />}
				suffix={
					[
						totals.not_offered &&
							`${totals.not_offered.toLocaleString("en-GB")} fix not in your repositories`,
						totals.no_fix &&
							`${totals.no_fix.toLocaleString("en-GB")} no fix yet`,
					]
						.filter(Boolean)
						.join(", ") || undefined
				}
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
