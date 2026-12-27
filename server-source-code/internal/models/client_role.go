package models

// RoleMSPClient is stored in users.role for client users and never has a role_permissions row; their real role is in msp_client_users.
const RoleMSPClient = "patchmon_msp_client"
