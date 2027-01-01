import { Plug, X } from "lucide-react";
import { useId, useRef, useState } from "react";
import { buildSetup, findApp, MCP_APPS } from "../../utils/mcpClientSetup";
import GuideLink from "../ui/GuideLink";
import ModalPortal from "../ui/ModalPortal";
import { useDialogFocus } from "../ui/useDialogFocus";
import CopyField from "./CopyField";

const TEXT = "text-sm text-secondary-600 dark:text-secondary-300";
const READ_ONLY =
	"These settings ask for read access only. The guide lists the other scopes.";

const Labelled = ({ label, value }) => (
	<div className="flex flex-col gap-1">
		<p className="text-sm font-medium text-secondary-700 dark:text-white">
			{label}
		</p>
		<CopyField value={value} label={label} />
	</div>
);

const Values = ({ client, mcpUrl }) => (
	<>
		<Labelled label="MCP URL" value={mcpUrl} />
		<Labelled label="Client ID" value={client.id} />
	</>
);

const Steps = ({ appId, client, mcpUrl, value }) => {
	switch (appId) {
		case "claude-code":
			return (
				<>
					<p className={TEXT}>
						Each user runs these commands in a terminal. If patchmon was already
						added to Claude Code, remove it first:
					</p>
					<CopyField
						value="claude mcp remove patchmon"
						label="Claude Code remove command"
					/>
					<p className={TEXT}>Then add PatchMon:</p>
					<CopyField value={value} label="Claude Code command" />
					<p className={TEXT}>
						Then start Claude Code, run /mcp, choose patchmon and sign in to
						PatchMon.
					</p>
				</>
			);
		case "claude":
			return (
				<>
					<p className={TEXT}>
						Claude connects from the internet, so it must be able to reach the
						MCP URL.
					</p>
					<ol
						className={`${TEXT} list-decimal pl-5 flex flex-col gap-1 [overflow-wrap:anywhere]`}
					>
						<li>
							In Claude, open Customize, then Connectors, click Add, then Add
							custom connector. On a Team or Enterprise plan, an owner first
							adds it for everyone in Organization settings, under Connectors.
						</li>
						<li>Enter the MCP URL below.</li>
						<li>
							Choose OAuth as the sign-in method, then Your own OAuth client
							(Claude may call it Use your own OAuth client).
						</li>
						<li>
							Enter the client ID below, leave the client secret empty and add
							the connector.
						</li>
						<li>
							Each user clicks Connect, signs in to PatchMon and clicks Allow
							access.
						</li>
					</ol>
					<Values client={client} mcpUrl={mcpUrl} />
				</>
			);
		case "codex":
			return (
				<>
					<p className={TEXT}>
						Add this to Codex's settings file, ~/.codex/config.toml:
					</p>
					<CopyField value={value} label="Codex settings" />
					<p className={TEXT}>
						Then sign in to PatchMon. Run this in a terminal:
					</p>
					<CopyField value="codex mcp login patchmon" label="Codex command" />
					<p className={TEXT}>{READ_ONLY}</p>
				</>
			);
		case "goose":
			return (
				<>
					<p className={TEXT}>
						Add this to Goose's settings file: ~/.config/goose/config.yaml on
						macOS and Linux, or %APPDATA%\Block\goose\config\config.yaml on
						Windows. If the file already has an extensions section, add only the
						patchmon part to it.
					</p>
					<CopyField value={value} label="Goose settings" />
					<p className={TEXT}>
						Goose opens PatchMon in the browser when it connects. Sign in and
						click Allow access.
					</p>
					<p className={TEXT}>{READ_ONLY}</p>
				</>
			);
		case "opencode":
			return (
				<>
					<p className={TEXT}>
						These settings are for OpenCode 2. They follow its documentation but
						have not been tested with PatchMon. The guide has tested settings
						for OpenCode 1.
					</p>
					<p className={TEXT}>
						Add this to OpenCode's settings file,
						~/.config/opencode/opencode.json. If the file already has an mcp
						section, add only the patchmon part to its servers.
					</p>
					<CopyField value={value} label="OpenCode settings" />
					<p className={TEXT}>
						Then sign in to PatchMon. Run this in a terminal:
					</p>
					<CopyField
						value="opencode mcp auth patchmon"
						label="OpenCode command"
					/>
					<p className={TEXT}>{READ_ONLY}</p>
				</>
			);
		default:
			return (
				<>
					<p className={TEXT}>
						Enter these values in the application. If it asks for a client
						secret, leave that empty.
					</p>
					<Values client={client} mcpUrl={mcpUrl} />
					{client.redirect_uris?.length > 0 && (
						<Labelled
							label="Redirect URIs"
							value={client.redirect_uris.join("\n")}
						/>
					)}
				</>
			);
	}
};

const problemText = (problem, app) => {
	switch (problem) {
		case "redirect":
			return `${app.label} cannot use this client's redirect URIs. Register a new client for it with a redirect URI such as ${app.needs}.`;
		case "mcp-url":
			return "PatchMon cannot show ready-made settings, because this server's MCP URL contains characters that are not safe to paste. Whoever runs the server can change its address. Registering another client does not help.";
		case "client-id":
			return "PatchMon cannot show ready-made settings, because the client ID contains characters that are not safe to paste. Register a new client whose ID has only letters, digits, dots, dashes and underscores.";
		default:
			return `PatchMon cannot show ready-made settings, because a redirect URI contains characters that are not safe to paste. Register a new client with a plain redirect URI such as ${app.needs}.`;
	}
};

const Problem = ({ problem, app }) => (
	<p className="text-sm text-warning-800 dark:text-warning-200 p-3 rounded-lg border border-warning-200 dark:border-warning-700 bg-warning-50 dark:bg-warning-900/30 [overflow-wrap:anywhere]">
		{problemText(problem, app)}
	</p>
);

const ClientSetupModal = ({ client, initialApp, mcpUrl, onClose }) => {
	const titleId = useId();
	const appField = useId();
	const panelRef = useRef(null);
	const [appId, setAppId] = useState(initialApp);
	const app = findApp(appId);
	const { value, problem } = buildSetup(appId, client, mcpUrl);

	useDialogFocus(panelRef, { isOpen: true, onClose });

	return (
		<ModalPortal>
			<div className="fixed inset-0 bg-black/50 flex items-center justify-center p-4 z-[120]">
				<button
					type="button"
					onClick={onClose}
					className="fixed inset-0 cursor-default"
					aria-label="Close"
				/>
				<div
					ref={panelRef}
					role="dialog"
					aria-modal="true"
					aria-labelledby={titleId}
					className="bg-white dark:bg-secondary-800 rounded-lg shadow-xl max-w-2xl w-full relative z-10 max-h-[85vh] flex flex-col"
				>
					<div className="px-6 py-4 border-b border-secondary-200 dark:border-secondary-600 flex-shrink-0 flex items-center justify-between gap-3">
						<h3
							id={titleId}
							className="text-lg font-medium text-secondary-900 dark:text-white flex items-center gap-2 min-w-0 [overflow-wrap:anywhere]"
						>
							<Plug className="h-5 w-5 text-primary-600 flex-shrink-0" />
							Connect {client.name}
						</h3>
						<button
							type="button"
							onClick={onClose}
							className="p-1 rounded hover:bg-secondary-100 dark:hover:bg-secondary-700 text-secondary-400 hover:text-secondary-600 dark:hover:text-secondary-200 min-h-[44px] min-w-[44px] md:min-h-0 md:min-w-0 flex items-center justify-center"
							aria-label="Close"
						>
							<X className="h-5 w-5" />
						</button>
					</div>
					<div className="px-6 py-4 flex flex-col gap-4 overflow-y-auto">
						{client.enabled === false && (
							<p className="text-sm text-warning-800 dark:text-warning-200">
								This client is disabled. Users cannot connect until you enable
								it.
							</p>
						)}
						<div>
							<label
								htmlFor={appField}
								className="block text-sm font-medium text-secondary-700 dark:text-white mb-1"
							>
								Show steps for
							</label>
							<select
								id={appField}
								value={appId}
								onChange={(e) => setAppId(e.target.value)}
								className="w-full min-h-[44px] md:min-h-0 px-3 py-2 border border-secondary-300 dark:border-secondary-600 rounded-md bg-white dark:bg-secondary-800 text-secondary-900 dark:text-white text-sm focus:ring-2 focus:ring-primary-500 focus:border-primary-500"
							>
								{MCP_APPS.map((option) => (
									<option key={option.id} value={option.id}>
										{option.label}
									</option>
								))}
							</select>
						</div>
						{problem ? (
							<Problem problem={problem} app={app} />
						) : (
							<Steps
								appId={appId}
								client={client}
								mcpUrl={mcpUrl}
								value={value}
							/>
						)}
						<GuideLink
							href={`https://patchmon.net/docs/patchmon-api-integrations-guide#${
								appId === "claude"
									? "mcp-connecting-claude"
									: appId === "claude-code"
										? "mcp-connecting-claude-code"
										: "mcp-connecting-other-clients"
							}`}
						>
							Integrations guide
						</GuideLink>
					</div>
					<div className="px-6 py-4 border-t border-secondary-200 dark:border-secondary-600 flex-shrink-0 flex justify-end">
						<button
							type="button"
							onClick={onClose}
							className="btn-primary min-h-[44px] md:min-h-0"
						>
							Done
						</button>
					</div>
				</div>
			</div>
		</ModalPortal>
	);
};

export default ClientSetupModal;
