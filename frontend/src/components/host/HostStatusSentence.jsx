import { useQuery } from "@tanstack/react-query";
import { useTick } from "../../hooks/useTick";
import { hostStatusSentence } from "../../utils/hostStatusSentence";
import { patchingAPI } from "../../utils/patchingApi";
import { rebootAPI } from "../../utils/rebootApi";
import { latestRebootQueryKey } from "../reboot/LatestRebootStatus";
import CutText, { ONE_LINE } from "../ui/CutText";

export const runningPatchRunQueryKey = (hostId) => [
	"patching-runs",
	hostId,
	"running",
];

export const useRunningPatchRun = (hostId) =>
	useQuery({
		queryKey: runningPatchRunQueryKey(hostId),
		queryFn: () =>
			patchingAPI
				.getRuns({ host_id: hostId, status: "running", limit: 5 })
				.then((data) => (data?.runs || []).find((r) => !r.dry_run) || null),
		enabled: Boolean(hostId),
		staleTime: 15 * 1000,
		refetchInterval: (query) => (query.state.data ? 15000 : 60000),
	});

const HostStatusSentence = ({
	hostId,
	host,
	wsStatus,
	hostDownThresholdSeconds,
	updateIntervalMinutes,
}) => {
	const now = useTick(60000);
	const { data: reboots } = useQuery({
		queryKey: latestRebootQueryKey(hostId),
		queryFn: () => rebootAPI.listForHost(hostId, 1),
		enabled: Boolean(hostId),
	});
	const { data: runningRun } = useRunningPatchRun(hostId);
	const sentence = hostStatusSentence({
		host,
		wsStatus,
		hostDownThresholdSeconds,
		updateIntervalMinutes,
		latestReboot: reboots?.[0],
		patchRunActive: Boolean(runningRun),
		now,
	});
	if (!sentence) return null;
	return (
		<p
			className="min-w-0 max-w-full text-sm font-medium text-secondary-800 dark:text-white"
			data-testid="host-status-sentence"
		>
			<CutText text={sentence} className={ONE_LINE} />
		</p>
	);
};

export default HostStatusSentence;
