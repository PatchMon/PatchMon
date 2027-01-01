import { OSIcon } from "../../utils/osIcons.jsx";
import InlineEdit from "../InlineEdit";
import CutText, { ONE_LINE } from "../ui/CutText";
import OverviewCard, { Field } from "./OverviewCard";
import UpgradeMethodField from "./UpgradeMethodField";

const validateName = (value) => {
	if (!value.trim()) return "Friendly name is required";
	if (value.trim().length > 100)
		return "Friendly name must be less than 100 characters";
	return null;
};

const validateIp = (value) => {
	const ip = value.trim();
	if (
		ip &&
		!/^(\d{1,3}\.){3}\d{1,3}$/.test(ip) &&
		!/^(?=.*:.*:)[0-9a-fA-F:]+(\d{1,3}(\.\d{1,3}){3})?$/.test(ip)
	)
		return "Invalid IP address format";
	return null;
};

const VALUE = "w-full text-sm [overflow-wrap:anywhere]";

const HostInfoCard = ({ host, canManage, onRename, onConnectionChange }) => (
	<OverviewCard
		title="Host information"
		bodyClassName="grid grid-cols-2 content-start gap-x-4 gap-y-3 lg:gap-y-2"
	>
		<Field label="Friendly Name">
			<InlineEdit
				value={host.friendly_name}
				onSave={onRename}
				disabled={!canManage}
				placeholder="Enter friendly name..."
				maxLength={100}
				validate={validateName}
				className={VALUE}
				cutClassName={ONE_LINE}
			/>
		</Field>
		<Field label="Hostname">
			<InlineEdit
				value={host.hostname || ""}
				onSave={(value) =>
					onConnectionChange({ hostname: value.trim() || null })
				}
				disabled={!canManage}
				placeholder="No hostname set (click to add)"
				maxLength={255}
				className={`font-mono ${VALUE}`}
				cutClassName={ONE_LINE}
			/>
		</Field>
		<Field label="Operating System">
			<span className="flex items-center gap-2">
				<OSIcon osType={host.os_type} className="h-4 w-4 flex-shrink-0" />
				<CutText
					text={[host.os_type, host.os_version].filter(Boolean).join(" ")}
					className={ONE_LINE}
				/>
			</span>
		</Field>
		<Field
			label={
				<>
					IP Address
					{host.primary_interface && (
						<span className="ml-2 text-amber-600 dark:text-amber-400">
							(from {host.primary_interface})
						</span>
					)}
				</>
			}
		>
			<InlineEdit
				value={host.ip || ""}
				onSave={(value) => onConnectionChange({ ip: value.trim() || null })}
				placeholder="No IP set (click to add)"
				disabled={!canManage || !!host.primary_interface}
				validate={validateIp}
				className={`font-mono ${VALUE}`}
				cutClassName={ONE_LINE}
			/>
		</Field>
		<UpgradeMethodField host={host} />
	</OverviewCard>
);

export default HostInfoCard;
