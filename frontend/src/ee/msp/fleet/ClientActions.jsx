import { ExternalLink } from "lucide-react";
import { clientActions, openableAddress } from "./fleetText";

const SMALL = "min-h-[44px] gap-1.5 px-2.5 py-1 md:min-h-0";
export const OUTLINE = `btn-outline ${SMALL}`;
const PRIMARY = `btn-primary ${SMALL}`;
export const DANGER =
	"inline-flex min-h-[44px] items-center rounded-md px-2 py-1 text-sm font-medium text-danger-600 hover:bg-danger-50 hover:text-danger-700 dark:text-danger-400 dark:hover:bg-danger-900/30 dark:hover:text-danger-300 md:min-h-0";
export const OFF = "disabled:cursor-not-allowed disabled:opacity-50";

const ACTIONS = {
	confirm: { label: "Confirm", className: PRIMARY, needsLicence: true },
	resume: { label: "Resume", className: PRIMARY, needsLicence: true },
	new_code: {
		label: "New code",
		className: OUTLINE,
		needsLicence: true,
		needsAddress: true,
	},
	cancel_code: { label: "Cancel code", className: OUTLINE },
	not_ours: { label: "Not ours", className: DANGER },
	remove: { label: "Remove", className: DANGER },
};

const ClientActions = ({
	client,
	canManage,
	ended,
	homeUsable,
	busy,
	onAction,
}) => {
	const address = openableAddress(client.member?.address);
	const actions = canManage
		? clientActions(client).filter(
				(key) => !(ended && ACTIONS[key].needsLicence),
			)
		: [];

	return (
		<div className="flex flex-wrap items-center gap-2">
			{address && (
				<a
					href={address}
					target="_blank"
					rel="noopener noreferrer"
					aria-label={`Open ${client.name} in a new tab`}
					className={OUTLINE}
				>
					Open
					<ExternalLink className="h-3.5 w-3.5" aria-hidden="true" />
				</a>
			)}
			{actions.map((key) => {
				const { label, className, needsAddress } = ACTIONS[key];
				return (
					<button
						key={key}
						type="button"
						onClick={() => onAction(key, client)}
						disabled={busy || (needsAddress && !homeUsable)}
						aria-label={`${label}: ${client.name}`}
						className={`${className} ${OFF} whitespace-nowrap`}
					>
						{label}
					</button>
				);
			})}
		</div>
	);
};

export default ClientActions;
