import pg from "pg";

// Direct database access for the e2e suite only: assertions no screen can show (what the server
// stores) and states no screen can set (a forced password change that keeps the account's keys).
// Approving, disabling and creating accounts go through the administration (helpers/admin.ts).
// The product never depends on it.

const URL = process.env.E2E_DATABASE_URL ?? "";
/** Schema of the main instance (`api`, `api-peer`). */
export const DB_SCHEMA = process.env.E2E_DB_SCHEMA ?? "zara";
/** Schema of the empty instance (`api-race`). */
export const RACE_SCHEMA = process.env.E2E_RACE_SCHEMA ?? "zara_race";

/** Runs one parameterised statement in `schema` and returns its rows. */
export async function query<T extends Record<string, unknown>>(
  sql: string,
  params: unknown[] = [],
  schema = DB_SCHEMA,
): Promise<T[]> {
  const client = new pg.Client({ connectionString: URL });
  await client.connect();
  try {
    await client.query(`SET search_path TO ${client.escapeIdentifier(schema)}`);
    const result = await client.query<T>(sql, params);
    return result.rows;
  } finally {
    await client.end();
  }
}

/** Sets an account's status (and optionally the forced password change) by email. */
export async function setAccountState(
  email: string,
  state: { status?: "pending" | "active" | "disabled"; mustChangePassword?: boolean },
): Promise<void> {
  await query(
    `UPDATE users SET status = COALESCE($2, status),
       must_change_password = COALESCE($3, must_change_password), updated_at = now(), updated_by = 'e2e'
     WHERE email = $1`,
    [email, state.status ?? null, state.mustChangePassword ?? null],
  );
}

/**
 * Every `table.column` of the schema whose stored value contains one of `needles` — as text in
 * text, character and JSON columns, as bytes in bytea columns.
 */
export async function columnsContaining(
  needles: { text?: string[]; bytes?: Buffer[] },
  schema = DB_SCHEMA,
): Promise<string[]> {
  const columns = await query<{ table_name: string; column_name: string; data_type: string }>(
    `SELECT c.table_name, c.column_name, c.data_type
       FROM information_schema.columns c
       JOIN information_schema.tables t ON t.table_schema = c.table_schema AND t.table_name = c.table_name
      WHERE c.table_schema = $1 AND t.table_type = 'BASE TABLE'
        AND c.data_type IN ('text', 'character varying', 'jsonb', 'json', 'bytea')`,
    [schema],
    schema,
  );
  const hits: string[] = [];
  for (const { table_name, column_name, data_type } of columns) {
    const column = `${pg.escapeIdentifier(table_name)}.${pg.escapeIdentifier(column_name)}`;
    const from = pg.escapeIdentifier(table_name);
    const checks: [string, unknown][] =
      data_type === "bytea"
        ? (needles.bytes ?? []).map((b) => [`position($1::bytea in ${column}) > 0`, b])
        : (needles.text ?? []).map((t) => [`position($1 in ${column}::text) > 0`, t]);
    for (const [predicate, value] of checks) {
      const rows = await query<{ n: string }>(
        `SELECT count(*) AS n FROM ${from} WHERE ${predicate}`,
        [value],
        schema,
      );
      if (Number(rows[0].n) > 0) hits.push(`${table_name}.${column_name}`);
    }
  }
  return hits;
}
