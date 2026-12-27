import { HardDrive, Network, Server, Terminal } from "lucide-react";
import { formatRelativeTime } from "../../../utils/api";
import { showsSELinuxStatus } from "../../../utils/hostPlatform";
import { getOSDisplayName } from "../../../utils/osIcons.jsx";

const list = (value) => (Array.isArray(value) ? value : []);

const gib = (value) =>
	value == null || Number.isNaN(Number(value))
		? null
		: `${Number(value).toFixed(2)} GiB`;

const Section = ({ icon: Icon, title, children }) => (
	<section className="card p-4 sm:p-6">
		<h2 className="mb-4 flex items-center gap-2 text-lg font-medium text-secondary-900 dark:text-white">
			<Icon className="h-5 w-5 text-primary-600" aria-hidden="true" />
			{title}
		</h2>
		{children}
	</section>
);

const Facts = ({ rows }) => (
	<dl className="grid grid-cols-1 gap-4 sm:grid-cols-2">
		{rows
			.filter(([, value]) => value)
			.map(([label, value]) => (
				<div key={label} className="min-w-0">
					<dt className="text-xs text-secondary-500 dark:text-white/70">
						{label}
					</dt>
					<dd className="mt-1 text-sm font-medium text-secondary-900 [overflow-wrap:anywhere] dark:text-white">
						{value}
					</dd>
				</div>
			))}
	</dl>
);

const Interface = ({ item }) => (
	<li className="rounded-lg border border-secondary-200 p-3 text-sm dark:border-secondary-600">
		<p className="font-medium text-secondary-900 dark:text-white">
			{item.name}
			{item.status && (
				<span
					className={`ml-2 ${item.status === "up" ? "badge-success" : "badge-secondary"}`}
				>
					{item.status === "up" ? "Up" : "Down"}
				</span>
			)}
		</p>
		{list(item.addresses).map((address) => (
			<p
				key={`${address.address}-${address.family}`}
				className="mt-1 font-mono text-xs text-secondary-600 [overflow-wrap:anywhere] dark:text-secondary-300"
			>
				{address.address}
				{address.netmask ?? ""}
			</p>
		))}
	</li>
);

const Disk = ({ disk, name }) => {
	const usage =
		typeof disk.usage === "number"
			? Math.min(100, Math.max(0, disk.usage))
			: null;
	return (
		<li className="rounded-lg border border-secondary-200 p-3 text-sm dark:border-secondary-600">
			<p className="font-medium text-secondary-900 dark:text-white">{name}</p>
			<p className="mt-1 text-xs text-secondary-600 dark:text-secondary-300">
				{[disk.size, disk.mountpoint].filter(Boolean).join(", ")}
			</p>
			{usage !== null && (
				<div className="mt-2 flex items-center gap-2 text-xs text-secondary-600 dark:text-secondary-300">
					<div
						aria-hidden="true"
						className="h-1.5 flex-1 overflow-hidden rounded-full bg-secondary-200 dark:bg-white/10"
					>
						<div
							className="h-full rounded-full bg-primary-600"
							style={{ width: `${usage}%` }}
						/>
					</div>
					{usage}% used
				</div>
			)}
		</li>
	);
};

const ClientHostOverview = ({ host, uptime }) => {
	const interfaces = list(host.network_interfaces);
	const disks = list(host.disk_details);
	const groups = list(host.host_group_memberships)
		.map((membership) => membership.host_groups?.name)
		.filter(Boolean);
	const load = list(host.load_average).filter((value) => value != null);

	return (
		<div className="grid grid-cols-1 items-start gap-4 sm:gap-6 lg:grid-cols-2">
			<Section icon={Server} title="Host information">
				<Facts
					rows={[
						["Name", host.friendly_name],
						["Hostname", host.hostname],
						["IP address", host.ip],
						[
							"Operating system",
							[getOSDisplayName(host.os_type), host.os_version]
								.filter(Boolean)
								.join(" "),
						],
						["Groups", groups.join(", ")],
						["Last report", formatRelativeTime(host.last_update)],
						["Agent version", host.agent_version],
					]}
				/>
			</Section>

			<Section icon={Terminal} title="System">
				<Facts
					rows={[
						["Uptime", uptime],
						["Architecture", host.architecture],
						["Running kernel", host.kernel_version],
						["Installed kernel", host.installed_kernel_version],
						["SELinux", showsSELinuxStatus(host) && host.selinux_status],
						["CPU", host.cpu_model],
						["CPU cores", host.cpu_cores],
						["Memory", gib(host.ram_installed)],
						["Swap", gib(host.swap_size)],
						[
							"Load average",
							load
								.map((value) =>
									typeof value === "number" ? value.toFixed(2) : value,
								)
								.join(", "),
						],
					]}
				/>
			</Section>

			{(interfaces.length > 0 || list(host.dns_servers).length > 0) && (
				<Section icon={Network} title="Network">
					<div className="flex flex-col gap-4">
						<Facts
							rows={[["DNS servers", list(host.dns_servers).join(", ")]]}
						/>
						<ul className="grid grid-cols-1 gap-3 sm:grid-cols-2">
							{interfaces.map((item) => (
								<Interface key={item.name} item={item} />
							))}
						</ul>
					</div>
				</Section>
			)}

			{disks.length > 0 && (
				<Section icon={HardDrive} title="Disks">
					<ul className="grid grid-cols-1 gap-3 sm:grid-cols-2">
						{disks.map((disk, index) => (
							<Disk
								key={`${disk.name ?? ""}-${disk.mountpoint ?? index}`}
								disk={disk}
								name={disk.name || `Disk ${index + 1}`}
							/>
						))}
					</ul>
				</Section>
			)}
		</div>
	);
};

export default ClientHostOverview;
