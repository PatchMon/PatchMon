import { usePortalSignup } from "../../hooks/usePortalSignup";
import { countText } from "../../utils/licenceDisplay";
import Headline from "./Headline";
import Panel from "./Panel";
import PortalButton from "./PortalButton";

const PACK_ACTIONS = {
	choose: { label: "Choose a plan", primary: true },
	change: { label: "Change plan" },
	add: { label: "Add packs", primary: true },
	buy: { label: "Buy packs", primary: true },
};

const HostsUsed = ({ seats }) => {
	const used = seats?.active_hosts_30d;
	if (used == null) return null;
	const { max_hosts: max, over } = seats;
	return (
		<div className="max-w-md">
			<div
				className={`flex items-baseline gap-3 text-sm ${max == null ? "" : "justify-between"}`}
			>
				<span className="text-secondary-700 dark:text-secondary-200">
					Hosts used
				</span>
				<span
					className={`font-medium tabular-nums ${over ? "text-danger-600 dark:text-danger-400" : "text-secondary-900 dark:text-white"}`}
				>
					{max == null
						? countText(used)
						: `${countText(used)} of ${countText(max)}`}
				</span>
			</div>
			{max > 0 && (
				<div
					className="mt-1.5 h-1.5 overflow-hidden rounded-full bg-secondary-200 dark:bg-white/10"
					aria-hidden="true"
				>
					<div
						className={`h-full rounded-full ${over ? "bg-danger-600 dark:bg-danger-400" : "bg-primary-600 dark:bg-primary-400"}`}
						style={{ width: `${Math.min((used / max) * 100, 100)}%` }}
					/>
				</div>
			)}
			<p className="mt-1.5 text-xs text-secondary-600 dark:text-secondary-300">
				Active in the last 30 days
			</p>
		</div>
	);
};

const PlanAction = ({ action, account, onOpen }) => {
	const { status, linkTo } = account;
	const portal = usePortalSignup();
	if (action === "pro") {
		const installId = status?.install?.install_id;
		return (
			installId && (
				<button
					type="button"
					onClick={() => portal.signup(status, "Buy PRO")}
					disabled={portal.busy}
					className="btn-primary min-h-[44px] w-fit disabled:cursor-not-allowed disabled:opacity-50"
				>
					{portal.text("Buy PRO")}
				</button>
			)
		);
	}
	const { label, primary } = PACK_ACTIONS[action];
	return (
		<PortalButton
			href={linkTo("addPacks")}
			screen="add_packs"
			onClick={onOpen}
			primary={primary}
		>
			{label}
		</PortalButton>
	);
};

const PlanCard = ({ account, view, onOpen }) => (
	<Panel title="Plan">
		<Headline name={view.name} lines={view.lines} />
		<HostsUsed seats={account.status?.seats} />
		{view.action && (
			<div className="mt-auto">
				<PlanAction action={view.action} account={account} onOpen={onOpen} />
			</div>
		)}
	</Panel>
);

export default PlanCard;
