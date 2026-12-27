import { useSearchParams } from "react-router-dom";
import { EXTERNAL, INTERNAL } from "./userAccess";

const CLIENT = "client:";

export const useAccessFilter = ({ shown, clients, loading, of }) => {
	const [params, setParams] = useSearchParams();
	const clientId = shown ? params.get("client") : null;
	const kind = shown ? params.get("access") : null;
	const client = clients.find(({ id }) => id === clientId);
	const value = client
		? `${CLIENT}${client.id}`
		: [INTERNAL, EXTERNAL].includes(kind)
			? kind
			: "";
	return {
		value,
		client,
		loading: Boolean(clientId) && loading,
		matches: (user) => {
			if (!value) return true;
			const access = of(user);
			return client ? access.clientId === client.id : access.kind === value;
		},
		choose: (next) =>
			setParams(
				(previous) => {
					const changed = new URLSearchParams(previous);
					changed.delete("client");
					changed.delete("access");
					if (next.startsWith(CLIENT)) {
						changed.set("client", next.slice(CLIENT.length));
					} else if (next) {
						changed.set("access", next);
					}
					return changed;
				},
				{ replace: true },
			),
	};
};

const AccessFilter = ({ filter, clients }) => (
	<select
		aria-label="Show users"
		value={filter.value}
		onChange={(event) => filter.choose(event.target.value)}
		className="w-full min-h-[44px] rounded-lg border border-secondary-300 bg-white px-3 py-2 text-secondary-900 focus:border-primary-500 focus:ring-2 focus:ring-primary-500 dark:border-secondary-600 dark:bg-secondary-800 dark:text-white sm:w-56 md:min-h-0"
	>
		<option value="">All users</option>
		<option value={INTERNAL}>Internal</option>
		<option value={EXTERNAL}>External</option>
		{clients.length > 0 && (
			<optgroup label="One client">
				{clients.map(({ id, name }) => (
					<option key={id} value={`${CLIENT}${id}`}>
						{name}
					</option>
				))}
			</optgroup>
		)}
	</select>
);

export default AccessFilter;
