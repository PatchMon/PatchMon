import { useQuery } from "@tanstack/react-query";
import { CheckCircle, ExternalLink, RefreshCw } from "lucide-react";
import { useEffect, useId } from "react";
import { Field, fieldProps } from "../../../components/settings/UsersTab";
import FleetNotice from "../fleet/FleetNotice";
import FormError from "../manage/FormError";
import { mspErrorText } from "../manage/useMspSave";
import { addressCheckQuery } from "./workspacesApi";

const CheckResult = ({ check, onCheck }) => {
	const { data, error } = useQuery(addressCheckQuery(check));
	const current = data ?? check;

	useEffect(() => {
		if (data && data.state !== check.state) onCheck(data);
	}, [data, check.state, onCheck]);

	if (current.state === "passed") {
		return (
			<p className="flex items-center gap-2 text-sm text-success-700 dark:text-success-300">
				<CheckCircle className="h-4 w-4 flex-shrink-0" aria-hidden="true" />
				{current.message}
			</p>
		);
	}
	if (error?.response?.status === 404) {
		return (
			<FleetNotice>
				{mspErrorText(error, "This check has ended. Start a new one.")}
			</FleetNotice>
		);
	}
	return (
		<FleetNotice>
			<p>{current.message}</p>
			{current.problem !== "wrong_host" && (
				<>
					<p className="mt-2">
						<a
							href={current.link}
							target="_blank"
							rel="noopener noreferrer"
							className="inline-flex min-h-[44px] items-center gap-1 font-medium underline md:min-h-0"
						>
							Check from this browser
							<ExternalLink className="h-4 w-4" aria-hidden="true" />
							<span className="sr-only">in a new tab</span>
						</a>
					</p>
					<p className="mt-1">
						If a page opens that says the address reaches PatchMon, come back
						here: this turns green by itself.
					</p>
				</>
			)}
		</FleetNotice>
	);
};

const AddressField = ({ value, onChange, check, onCheck, start, error }) => {
	const id = useId();
	const run = () => {
		if (value.trim() && !start.isPending) start.mutate(value.trim());
	};
	return (
		<div className="flex flex-col gap-3">
			<Field
				id={id}
				label="Address"
				required
				error={error}
				hint="Only the name, for example acme.example.com. It needs a DNS record and a proxy host that lead to this server and pass the name on."
			>
				<div className="flex flex-col gap-2 sm:flex-row">
					<input
						{...fieldProps(id, error, true)}
						type="text"
						inputMode="url"
						autoComplete="off"
						autoCapitalize="none"
						spellCheck={false}
						value={value}
						onChange={(event) => onChange(event.target.value)}
						onKeyDown={(event) => {
							if (event.key !== "Enter") return;
							event.preventDefault();
							run();
						}}
					/>
					<button
						type="button"
						onClick={run}
						disabled={!value.trim() || start.isPending}
						className="btn-outline min-h-[44px] flex-shrink-0 gap-2 disabled:cursor-not-allowed disabled:opacity-50 md:min-h-0"
					>
						{start.isPending && <RefreshCw className="h-4 w-4 animate-spin" />}
						{start.isPending
							? "Checking..."
							: check
								? "Check again"
								: "Check address"}
					</button>
				</div>
			</Field>
			<div aria-live="polite">
				{check && !start.isPending && (
					<CheckResult key={check.id} check={check} onCheck={onCheck} />
				)}
			</div>
			<FormError>
				{start.error &&
					mspErrorText(start.error, "Could not check the address")}
			</FormError>
		</div>
	);
};

export default AddressField;
