const CLIENT_ROLE = "patchmon_msp_client";

export const isClientUser = (user) => user?.role === CLIENT_ROLE;
