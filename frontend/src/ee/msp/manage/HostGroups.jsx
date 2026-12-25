import SettingsHostGroups from "../../../pages/settings/SettingsHostGroups";
import { useGroupClients } from "./useClientDirectory";

const HostGroups = () => (
	<SettingsHostGroups groupClients={useGroupClients()} />
);

export default HostGroups;
