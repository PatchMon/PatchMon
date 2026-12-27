import { Building2 } from "lucide-react";
import { useId } from "react";
import { useWorkspacesOn } from "../workspaces/useWorkspacesOn";
import { CLIENT_PLACES } from "./clientPlaces";
import FleetDialog, { CancelButton, SubmitButton } from "./FleetDialog";

const FACTS = [
	["login", "Their login"],
	["note", "Good to know"],
	["next", "Next step"],
];

const PlaceCard = ({ place, group, checked, refused, onChoose }) => {
	const disabled = Boolean(refused);
	const workspacesOn = useWorkspacesOn();
	return (
		<label
			className={`flex flex-1 flex-col gap-3 rounded-lg border-2 p-4 has-[:focus-visible]:ring-2 has-[:focus-visible]:ring-primary-500 has-[:focus-visible]:ring-offset-2 dark:has-[:focus-visible]:ring-offset-secondary-900 ${
				checked
					? "border-primary-500 bg-primary-50 dark:bg-primary-900/30"
					: "border-secondary-300 dark:border-secondary-600"
			} ${disabled ? "cursor-not-allowed opacity-60" : "cursor-pointer"}`}
		>
			<span className="flex items-center gap-2 text-base font-medium text-secondary-900 dark:text-white">
				<input
					type="radio"
					name={group}
					value={place.key}
					checked={checked}
					disabled={disabled}
					onChange={() => onChoose(place.key)}
					aria-label={place.name}
					aria-describedby={`${group}-${place.key}`}
					className="h-4 w-4 flex-shrink-0 accent-primary-600 focus:outline-none"
				/>
				{place.name}
			</span>
			<span
				id={`${group}-${place.key}`}
				className="flex flex-col gap-3 text-sm text-secondary-700 dark:text-secondary-200"
			>
				<span>
					{(workspacesOn && place.textBesideWorkspaces) || place.text}
				</span>
				{FACTS.map(([key, label]) => (
					<span key={key} className="flex flex-col">
						<span className="text-xs font-medium text-secondary-500 dark:text-secondary-400">
							{label}
						</span>
						<span>{place[key]}</span>
					</span>
				))}
				{disabled && (
					<span className="text-warning-700 dark:text-warning-300">
						{refused}
					</span>
				)}
			</span>
		</label>
	);
};

const ClientPlaceForm = ({ place, places, onChoose, onContinue, onClose }) => {
	const group = useId();
	return (
		<FleetDialog
			title="Add client"
			icon={Building2}
			wide
			onClose={onClose}
			onSubmit={() => place && onContinue()}
			footer={
				<>
					<CancelButton onClick={onClose} />
					<SubmitButton disabled={!place}>Continue</SubmitButton>
				</>
			}
		>
			<fieldset>
				<legend className="mb-3 text-base font-medium text-secondary-900 dark:text-white">
					Where should this client live?
				</legend>
				<div className="flex flex-col gap-3 sm:flex-row sm:gap-4">
					{CLIENT_PLACES.filter(({ key }) => key in places).map((option) => (
						<PlaceCard
							key={option.key}
							place={option}
							group={group}
							checked={place === option.key}
							refused={places[option.key]}
							onChoose={onChoose}
						/>
					))}
				</div>
			</fieldset>
			<p className="text-sm text-secondary-600 dark:text-secondary-300">
				Moving a client later means enrolling its hosts again.
			</p>
		</FleetDialog>
	);
};

export default ClientPlaceForm;
