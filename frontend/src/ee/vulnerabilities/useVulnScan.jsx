import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useCallback, useEffect, useRef, useState } from "react";
import { Link } from "react-router-dom";
import LicenceLimitLink from "../../components/licence/LicenceLimitLink";
import { useToast } from "../../contexts/ToastContext";
import { useWorkspacesOn } from "../msp/workspaces/useWorkspacesOn";
import {
	invalidateVulnLists,
	invalidateVulnResults,
	isLimitReason,
	scanErrorMessage,
	scanPollMs,
	scanResultMessage,
	scanWaitsFor,
	vulnAPI,
	vulnKeys,
} from "./vulnApi";
import { lastScanText, noCoverageText, scanProblemText } from "./vulnUtils";

const POLL_MS = 10000;
const POLL_FOR_MS = 3 * 60 * 1000;

const WATCH_FOR_MS = 15 * 60 * 1000;

export const WATCH_STOPPED_TEXT =
	"PatchMon stopped watching for changes after 15 minutes. Refresh to see the current state.";

// useScanWatch follows the scans of a host through the small scan endpoint and reloads the results once, when a scan ends.
export const useScanWatch = (hostId, { enabled = true } = {}) => {
	const queryClient = useQueryClient();
	const wait = useRef({ what: null, since: 0 });
	const ended = useRef(undefined);
	const [stopped, setStopped] = useState(false);
	const { data, dataUpdatedAt, refetch } = useQuery({
		queryKey: vulnKeys.hostScan(hostId),
		queryFn: () => vulnAPI.getHostScan(hostId),
		enabled: Boolean(hostId) && enabled,
		retry: false,
		refetchInterval: (query) =>
			stopped ? false : scanPollMs(query.state.data),
	});

	useEffect(() => {
		if (!data || !dataUpdatedAt) return;
		const what = scanWaitsFor(data);
		if (what !== wait.current.what) {
			wait.current = { what, since: dataUpdatedAt };
			setStopped(false);
		} else if (what && dataUpdatedAt - wait.current.since >= WATCH_FOR_MS) {
			setStopped(true);
		}
		const at = data.last_scan?.finished_at ?? null;
		if (ended.current !== undefined && ended.current !== at)
			invalidateVulnResults(queryClient);
		ended.current = at;
	}, [data, dataUpdatedAt, queryClient]);

	const resume = useCallback(() => {
		wait.current = { what: null, since: 0 };
		setStopped(false);
		if (enabled) refetch();
	}, [enabled, refetch]);

	return { state: data, stopped, resume };
};

const PROGRESS_TEXT = {
	requested:
		"The agent was asked to scan this host. The scan starts by itself, and the results appear here.",
	running:
		"A scan of this host is running. The results appear here when it ends.",
};

// useHostScan is all that a host's page says about its scans. view is the answer of GET /vulnerabilities/hosts/{id}.
export const useHostScan = (
	hostId,
	view,
	{ canScan = false, clientMode = false, provider = false } = {},
) => {
	const watch = useScanWatch(hostId, { enabled: !clientMode });
	const host = view?.host || {};
	const state = watch.state ?? host;
	const lastScan = watch.state?.last_scan ?? view?.last_scan ?? null;
	const block =
		state.scan_block ??
		(!watch.state && host.limit_reason
			? { reason: host.limit_reason, limit: host.limit_value }
			: null);
	const progress = PROGRESS_TEXT[state.scan_progress] ?? null;
	const options = { os: host.os, provider, canScan };
	const problem = scanProblemText(lastScan, options);
	return {
		block,
		showsBlock: Boolean(
			block &&
				!(progress && block.reason === "scan_running") &&
				(canScan || isLimitReason(block.reason)) &&
				!clientMode,
		),
		progress,
		lastScan,
		problem,
		lastScanText: lastScanText(lastScan, options),
		noCoverage: state.no_coverage ? noCoverageText(host.os) : null,
		disabled: Boolean(block || progress),
		again: Boolean(problem) && lastScan?.reason !== "no_data",
		stoppedText: watch.stopped ? WATCH_STOPPED_TEXT : null,
		resume: watch.resume,
	};
};

export const useVulnScan = () => {
	const queryClient = useQueryClient();
	const toast = useToast();
	const workspacesOn = useWorkspacesOn();
	const [pollUntil, setPollUntil] = useState(null);

	useEffect(() => {
		if (!pollUntil) return undefined;
		const id = setInterval(() => {
			if (Date.now() > pollUntil) {
				setPollUntil(null);
				return;
			}
			invalidateVulnLists(queryClient);
		}, POLL_MS);
		return () => clearInterval(id);
	}, [pollUntil, queryClient]);

	const mutation = useMutation({
		mutationFn: ({ body }) => vulnAPI.scan(body),
		onSuccess: (res, { body, done }) => {
			const m = scanResultMessage(res, body);
			const content =
				m.licenceLink || m.resultsOf ? (
					<span>
						{m.text}{" "}
						{m.resultsOf && (
							<Link
								to={`/hosts/${m.resultsOf}?tab=vulnerabilities`}
								className="underline font-medium"
							>
								See the results
							</Link>
						)}{" "}
						{m.licenceLink && <LicenceLimitLink />}
					</span>
				) : (
					m.text
				);
			if (m.level === "warning") toast.warning(content);
			else toast.success(content);
			done?.();
			invalidateVulnLists(queryClient);
			if (res?.queued?.length) setPollUntil(Date.now() + POLL_FOR_MS);
		},
		onError: (error) => toast.error(scanErrorMessage(error, workspacesOn)),
	});

	return {
		run: (body, done) => mutation.mutate({ body, done }),
		isPending: mutation.isPending,
	};
};
