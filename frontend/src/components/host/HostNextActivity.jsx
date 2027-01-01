import { useQuery } from "@tanstack/react-query";
import { CalendarClock } from "lucide-react";
import { Link } from "react-router-dom";
import { useTick } from "../../hooks/useTick";
import { getGlobalTimezone } from "../../utils/api";
import { nextActivityText } from "../../utils/nextActivity";
import { patchingAPI } from "../../utils/patchingApi";
import CutText, { ONE_LINE } from "../ui/CutText";
import Tooltip from "../ui/Tooltip";

const EVERY = 60 * 1000;

const LINK =
	"inline-flex min-w-0 items-center min-h-[44px] md:min-h-0 text-left text-primary-600 dark:text-primary-400 hover:underline";

const HostNextActivity = ({ hostId, onOpenPolicy }) => {
	const now = useTick(EVERY);
	const { data, isError } = useQuery({
		queryKey: ["patching-runs", hostId, "next-activity"],
		queryFn: () => patchingAPI.getNextActivity(hostId),
		enabled: Boolean(hostId),
		staleTime: EVERY,
		refetchInterval: EVERY,
	});
	const text =
		isError && !data
			? "Next: could not be loaded"
			: nextActivityText(data, { now, timezone: getGlobalTimezone() });
	if (!text) return null;
	const byPolicy = ["window", "available", "halted"].includes(data?.kind);
	const to = data?.run_id
		? `/patching/runs/${data.run_id}`
		: data?.kind === "reboot" && "?tab=activity&type=reboot&since=all";
	const label = <span className="lg:truncate">{text}</span>;
	return (
		<p
			className="flex min-w-0 items-start gap-1.5 text-sm text-secondary-600 dark:text-secondary-300"
			data-testid="host-next-activity"
		>
			<CalendarClock
				className="mt-3.5 md:mt-0.5 h-4 w-4 flex-shrink-0"
				aria-hidden="true"
			/>
			{to ? (
				<Tooltip content={text} side="bottom">
					<Link to={to} className={LINK}>
						{label}
					</Link>
				</Tooltip>
			) : byPolicy && onOpenPolicy ? (
				<Tooltip content={text} side="bottom">
					<button type="button" onClick={onOpenPolicy} className={LINK}>
						{label}
					</button>
				</Tooltip>
			) : (
				<span className="inline-flex min-w-0 items-center min-h-[44px] md:min-h-0">
					<CutText text={text} className={ONE_LINE} />
				</span>
			)}
		</p>
	);
};

export default HostNextActivity;
