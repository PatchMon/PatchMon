import { useId } from "react";
import { Link } from "react-router-dom";
import { Field, fieldProps } from "../../../components/settings/UsersTab";

export const NoClientYet = () => (
	<p className="rounded-md border border-primary-200 bg-primary-50 p-4 text-sm text-primary-800 dark:border-primary-700 dark:bg-primary-900/30 dark:text-primary-100">
		An external user belongs to a client, and there is no client yet.{" "}
		<Link to="/fleet" className="font-medium underline">
			Add a client on the Fleet page
		</Link>
		.
	</p>
);

const ClientField = ({ clients, value, onChange, error }) => {
	const id = useId();
	return (
		<Field id={id} label="Client" required error={error}>
			<select
				{...fieldProps(id, error)}
				value={value}
				onChange={(event) => onChange(event.target.value)}
			>
				<option value="">Choose a client</option>
				{clients.map((client) => (
					<option key={client.id} value={client.id}>
						{client.name}
					</option>
				))}
			</select>
		</Field>
	);
};

export default ClientField;
