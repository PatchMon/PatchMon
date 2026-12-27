import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Check, Network } from "lucide-react";
import { useId, useState } from "react";
import { useToast } from "../../../contexts/ToastContext";
import { formatDate } from "../../../utils/api";
import FleetDialog, { CancelButton, SubmitButton } from "./FleetDialog";
import FleetNotice from "./FleetNotice";
import { fleetMembershipQuery, membershipAPI } from "./fleetApi";
import { errorCode, joinErrorText, shareText } from "./fleetText";
import ProvidedTerms from "./ProvidedTerms";

const DEAD_CODE = ["code_invalid", "code_used", "code_refused"];

export const ShareList = ({ shares }) => (
	<ul className="flex flex-col gap-1 text-sm text-secondary-700 dark:text-secondary-200">
		{(shares ?? []).map((key) => (
			<li key={key} className="flex items-start gap-2">
				<Check
					className="mt-0.5 h-4 w-4 flex-shrink-0 text-secondary-400"
					aria-hidden="true"
				/>
				{shareText(key)}
			</li>
		))}
	</ul>
);

const JoinFleetDialog = ({ onClose }) => {
	const queryClient = useQueryClient();
	const toast = useToast();
	const codeId = useId();
	const [code, setCode] = useState("");
	const [found, setFound] = useState(null);
	const [failure, setFailure] = useState(null);

	const refresh = () =>
		queryClient.invalidateQueries({ queryKey: fleetMembershipQuery.queryKey });
	const fail = (fallback) => (error) => {
		refresh();
		setFailure(joinErrorText(error, fallback, found?.home.host));
		if (DEAD_CODE.includes(errorCode(error))) setFound(null);
	};
	const lookup = useMutation({
		mutationFn: membershipAPI.lookup,
		gcTime: 0,
		onMutate: () => setFailure(null),
		onSuccess: setFound,
		onError: fail("Could not check the code. Try again."),
	});
	const join = useMutation({
		mutationFn: membershipAPI.join,
		gcTime: 0,
		onMutate: () => setFailure(null),
		onSuccess: (membership) => {
			queryClient.setQueryData(fleetMembershipQuery.queryKey, membership);
			if (found.licence_included && !membership.licence) {
				toast.warning(
					`You joined the fleet, but ${found.home.host} does not provide a licence with this code.`,
					0,
				);
			} else {
				toast.success(`Joined the fleet at ${found.home.host}`);
			}
			onClose();
		},
		onError: fail("Could not join the fleet. Try again."),
	});
	const pending = lookup.isPending || join.isPending;

	const close = () => {
		if (!pending) onClose();
	};
	const submit = () => {
		if (pending) return;
		if (found) {
			join.mutate({ code, licenceIncluded: found.licence_included });
		} else if (code) lookup.mutate(code);
		else setFailure("Paste the join code first.");
	};

	return (
		<FleetDialog
			key={found ? "confirm" : "code"}
			title="Join a fleet"
			icon={Network}
			onClose={close}
			onSubmit={submit}
			footer={
				<>
					<CancelButton onClick={close} />
					<SubmitButton pending={pending}>
						{found ? "Join this fleet" : "Look up"}
					</SubmitButton>
				</>
			}
		>
			{failure && (
				<FleetNotice tone="danger" role="alert">
					{failure}
				</FleetNotice>
			)}
			{found ? (
				<>
					<div className="flex flex-col gap-1">
						<p className="text-sm text-secondary-600 dark:text-secondary-300">
							This server will join the fleet at
						</p>
						<p
							data-testid="home-host"
							className="text-2xl font-semibold text-secondary-900 [overflow-wrap:anywhere] dark:text-white"
						>
							{found.home.host}
						</p>
						{found.home.name && (
							<p className="flex flex-wrap items-center gap-2 text-sm text-secondary-700 dark:text-secondary-200">
								<span className="[overflow-wrap:anywhere]">
									It calls itself {found.home.name}
								</span>
								{!found.home.name_verified && (
									<span className="badge-warning">Not verified</span>
								)}
							</p>
						)}
						<p className="text-sm text-secondary-600 dark:text-secondary-300">
							Go on only if this is your provider's address. Anyone can use any
							name.
						</p>
					</div>
					<div className="flex flex-col gap-2">
						<h4 className="text-sm font-medium text-secondary-900 dark:text-white">
							What it gets from this server
						</h4>
						<ShareList shares={found.shares} />
						<p className="text-sm text-secondary-600 dark:text-secondary-300">
							It also sees the IP address this server connects from. It does not
							get host names, package names or user accounts, and it cannot sign
							in here or change your hosts.
						</p>
					</div>
					{found.licence_included && (
						<ProvidedTerms name={found.home.name || found.home.host} />
					)}
					<p className="text-sm text-secondary-600 dark:text-secondary-300">
						{found.licence_included
							? "If this server has a working licence of its own, it keeps that one. "
							: "Your licence stays as it is. "}
						{found.confirms_itself
							? "This server is in the fleet as soon as you join."
							: "Your provider checks and confirms this server after you join."}{" "}
						The code works until {formatDate(found.code_expires_at)}.
					</p>
				</>
			) : (
				<div>
					<label htmlFor={codeId} className="label mb-1">
						Join code from your provider
					</label>
					<textarea
						id={codeId}
						rows={4}
						autoComplete="off"
						autoCapitalize="off"
						spellCheck={false}
						value={code}
						onChange={(event) => {
							setCode(event.target.value.replace(/\s+/g, ""));
							setFailure(null);
						}}
						onKeyDown={(event) => {
							if (event.key !== "Enter") return;
							event.preventDefault();
							submit();
						}}
						className="input font-mono"
					/>
					<p className="mt-1 text-sm text-secondary-500 dark:text-secondary-400">
						You see who it belongs to and what is shared before you join.
					</p>
				</div>
			)}
		</FleetDialog>
	);
};

export default JoinFleetDialog;
