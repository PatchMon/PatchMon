import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { Link } from "react-router-dom";
import LicenceLimitLink from "../../components/licence/LicenceLimitLink";
import { useToast } from "../../contexts/ToastContext";
import { useWorkspacesOn } from "../msp/workspaces/useWorkspacesOn";
import {
	invalidateVulnData,
	scanErrorMessage,
	scanResultMessage,
	vulnAPI,
} from "./vulnApi";

const POLL_MS = 10000;
const POLL_FOR_MS = 3 * 60 * 1000;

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
			invalidateVulnData(queryClient);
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
			invalidateVulnData(queryClient);
			if (res?.queued?.length) setPollUntil(Date.now() + POLL_FOR_MS);
		},
		onError: (error) => toast.error(scanErrorMessage(error, workspacesOn)),
	});

	return {
		run: (body, done) => mutation.mutate({ body, done }),
		isPending: mutation.isPending,
	};
};
