import { Star, Wifi } from "lucide-react";

const hasRows = (list) => Array.isArray(list) && list.length > 0;

const HostNetworkSection = ({
	host,
	canManage,
	onSetPrimary,
	settingPrimary,
}) => {
	if (!hasRows(host.dns_servers) && !hasRows(host.network_interfaces)) {
		return (
			<div className="text-center py-8">
				<Wifi className="h-8 w-8 text-secondary-400 mx-auto mb-2" />
				<p className="text-sm text-secondary-500 dark:text-white">
					No network information available
				</p>
			</div>
		);
	}
	return (
		<div className="space-y-6">
			{host.dns_servers &&
				Array.isArray(host.dns_servers) &&
				host.dns_servers.length > 0 && (
					<div>
						<h4 className="text-sm font-medium text-secondary-900 dark:text-white mb-3 flex items-center gap-2">
							<Wifi className="h-4 w-4 text-primary-600 dark:text-primary-400" />
							DNS Servers
						</h4>
						<div className="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-3">
							{host.dns_servers.map((dns) => (
								<div
									key={dns}
									className="bg-secondary-50 dark:bg-secondary-700 p-3 rounded-lg border border-secondary-200 dark:border-secondary-600"
								>
									<p className="font-mono text-sm font-medium text-secondary-900 dark:text-white">
										{dns}
									</p>
								</div>
							))}
						</div>
					</div>
				)}

			{host.network_interfaces &&
				Array.isArray(host.network_interfaces) &&
				host.network_interfaces.length > 0 && (
					<div>
						<h4 className="text-sm font-medium text-secondary-900 dark:text-white mb-4 flex items-center gap-2">
							<Wifi className="h-4 w-4 text-primary-600 dark:text-primary-400" />
							Network Interfaces
						</h4>
						<div className="grid grid-cols-1 md:grid-cols-2 gap-4">
							{host.network_interfaces.map((iface) => (
								<div
									key={iface.name}
									className="border border-secondary-200 dark:border-secondary-700 rounded-lg p-4 bg-secondary-50 dark:bg-secondary-900/50"
								>
									<div className="flex items-center justify-between mb-3">
										<div className="flex items-center gap-2">
											<p className="font-semibold text-secondary-900 dark:text-white text-sm">
												{iface.name}
											</p>
											{iface.type && (
												<span className="text-xs text-secondary-500 dark:text-white bg-secondary-200 dark:bg-secondary-700 px-2 py-0.5 rounded">
													{iface.type}
												</span>
											)}
											{iface.status && (
												<span
													className={`text-xs font-medium px-2 py-0.5 rounded ${
														iface.status === "up"
															? "bg-green-100 text-green-800 dark:bg-green-900 dark:text-green-200"
															: "bg-red-100 text-red-800 dark:bg-red-900 dark:text-red-200"
													}`}
												>
													{iface.status === "up" ? "UP" : "DOWN"}
												</span>
											)}
										</div>
										{canManage && (
											<button
												type="button"
												onClick={() =>
													onSetPrimary(
														host?.primary_interface === iface.name
															? null
															: iface.name,
													)
												}
												disabled={settingPrimary}
												className="p-1 rounded hover:bg-secondary-200 dark:hover:bg-secondary-700 transition-colors"
												title={
													host?.primary_interface === iface.name
														? "Clear main interface"
														: "Set as main interface"
												}
											>
												<Star
													className={`h-4 w-4 ${
														host?.primary_interface === iface.name
															? "fill-amber-400 text-amber-500"
															: "text-secondary-400 hover:text-amber-500"
													}`}
												/>
											</button>
										)}
									</div>

									<div className="grid grid-cols-1 md:grid-cols-2 gap-3 text-xs mb-3">
										{iface.macAddress && (
											<div>
												<p className="text-secondary-500 dark:text-white mb-0.5">
													MAC Address
												</p>
												<p className="font-mono text-secondary-900 dark:text-white">
													{iface.macAddress}
												</p>
											</div>
										)}
										{iface.mtu && (
											<div>
												<p className="text-secondary-500 dark:text-white mb-0.5">
													MTU
												</p>
												<p className="text-secondary-900 dark:text-white">
													{iface.mtu}
												</p>
											</div>
										)}
										{iface.linkSpeed && iface.linkSpeed > 0 && (
											<div>
												<p className="text-secondary-500 dark:text-white mb-0.5">
													Link Speed
												</p>
												<p className="text-secondary-900 dark:text-white">
													{iface.linkSpeed} Mbps
													{iface.duplex && ` (${iface.duplex} duplex)`}
												</p>
											</div>
										)}
									</div>

									{iface.addresses &&
										Array.isArray(iface.addresses) &&
										iface.addresses.length > 0 && (
											<div className="space-y-2 pt-3 border-t border-secondary-200 dark:border-secondary-700">
												<p className="text-xs font-medium text-secondary-500 dark:text-white mb-2">
													IP Addresses
												</p>
												<div className="space-y-2">
													{iface.addresses.map((addr) => (
														<div
															key={`${addr.address}-${addr.family}`}
															className="bg-white dark:bg-secondary-800 rounded p-2 border border-secondary-200 dark:border-secondary-700"
														>
															<div className="flex items-center gap-2 mb-1">
																<span
																	className={`inline-flex items-center px-1.5 py-0.5 rounded text-xs font-medium ${
																		addr.family === "inet6"
																			? "bg-blue-100 text-blue-800 dark:bg-blue-900 dark:text-blue-200"
																			: "bg-green-100 text-green-800 dark:bg-green-900 dark:text-green-200"
																	}`}
																>
																	{addr.family === "inet6" ? "inet6" : "inet"}
																</span>
																<span className="font-mono text-sm font-semibold text-secondary-900 dark:text-white">
																	{addr.address}
																	{addr.netmask && (
																		<span className="text-secondary-500 dark:text-white ml-1">
																			{addr.netmask}
																		</span>
																	)}
																</span>
															</div>
															{addr.gateway && (
																<div className="text-xs text-secondary-600 dark:text-white ml-1">
																	Gateway:{" "}
																	<span className="font-mono">
																		{addr.gateway}
																	</span>
																</div>
															)}
														</div>
													))}
												</div>
											</div>
										)}
								</div>
							))}
						</div>
					</div>
				)}
		</div>
	);
};

export default HostNetworkSection;
