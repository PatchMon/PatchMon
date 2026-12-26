import { Building2 } from "lucide-react";
import { useId, useState } from "react";
import { ModalShell } from "../../../components/settings/UsersTab";
import FormButtons from "../manage/FormButtons";

const CHOICES = [
	{
		key: "shared",
		name: "Shared workspace",
		text: "Their users sign in here and see only the hosts in their host groups.",
	},
	{
		key: "own",
		name: "Own workspace",
		text: "Their own address, database, users and settings, on this server. Good for clients who want to run their PatchMon themselves.",
	},
];

const ChooseClientModal = ({ server, onChoose, onClose }) => {
	const group = useId();
	const [choice, setChoice] = useState("shared");
	const refused = server.state === "ready" ? null : server.message;

	const submit = (event) => {
		event.preventDefault();
		onChoose(choice);
	};

	return (
		<ModalShell
			title="Add client"
			icon={Building2}
			onClose={onClose}
			onSubmit={submit}
			footer={<FormButtons onClose={onClose} label="Continue" />}
		>
			<fieldset className="m-0 flex flex-col gap-3 border-0 p-0">
				<legend className="mb-3 text-sm font-medium text-secondary-900 dark:text-white">
					Where should this client live?
				</legend>
				{CHOICES.map(({ key, name, text }) => {
					const disabled = key === "own" && refused !== null;
					return (
						<label
							key={key}
							className={`flex flex-col gap-1 rounded-lg border-2 p-4 text-sm has-[:focus-visible]:ring-2 has-[:focus-visible]:ring-primary-500 ${
								choice === key
									? "border-primary-500 bg-primary-50 dark:bg-primary-900/30"
									: "border-secondary-300 dark:border-secondary-600"
							} ${disabled ? "cursor-not-allowed" : "cursor-pointer"}`}
						>
							<span className="flex items-center gap-2 text-base font-medium text-secondary-900 dark:text-white">
								<input
									type="radio"
									name={group}
									value={key}
									checked={choice === key}
									disabled={disabled}
									onChange={() => setChoice(key)}
									aria-label={name}
									aria-describedby={`${group}-${key}`}
									className="h-4 w-4 flex-shrink-0 accent-primary-600 focus:outline-none"
								/>
								{name}
							</span>
							<span
								id={`${group}-${key}`}
								className="text-secondary-700 dark:text-secondary-200"
							>
								{text}
								{disabled && (
									<span className="mt-1 block text-warning-700 dark:text-warning-300">
										{refused}
									</span>
								)}
							</span>
						</label>
					);
				})}
			</fieldset>
			<p className="text-sm text-secondary-600 dark:text-secondary-300">
				Moving a client later means enrolling its hosts again.
			</p>
		</ModalShell>
	);
};

export default ChooseClientModal;
