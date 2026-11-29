// Permission codes and the one client-side check, mirroring the server's ladder
// (apps/api/internal/services/access.go): Global-ReadWrite passes every check.

export const Permissions = Object.freeze({
  globalReadWrite: "Global-ReadWrite",
  vaultRead: "Vault-Read",
  vaultWrite: "Vault-Write",
});

export function hasPermission(user: { permissions: string[] } | null, code: string): boolean {
  if (!user) return false;
  return user.permissions.includes(Permissions.globalReadWrite) || user.permissions.includes(code);
}
