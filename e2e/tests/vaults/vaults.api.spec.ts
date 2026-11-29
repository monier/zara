import { randomUUID } from "node:crypto";
import * as allure from "allure-js-commons";
import { CSRF, newClientAddress, uniqueEmail } from "../../helpers/accounts";
import { adminApi, apiSignIn, randomKeyMaterial } from "../../helpers/admin";
import { query } from "../../helpers/db";
import {
  OwnerApi,
  apiOwner,
  randomPayload,
  randomVaultBody,
  settleTemporaryPassword,
} from "../../helpers/vaults";
import { expect, test } from "../../fixtures/test";

// @api: the server's own rules for vaults — ownership, limits, expiry, revisions, the live stream
// across instances — and the two account rules this draft closes: an account that must change its
// password reaches nothing else (run note b), and deleting or resetting an account deletes its
// vaults (run note a).

const PEER_URL = process.env.E2E_PEER_URL ?? "http://api-peer:8080";
const HOUR = 3_600_000;
const MiB = 1024 ** 2;

interface StreamEvent {
  event: string;
  id: string;
  data: { vaultId: string; seq: number; type: string; itemId?: string };
}

/** Opens an owner stream with Node's fetch and yields its events as they arrive. */
async function openStream(baseURL: string, vaultId: string, cookie: string, lastEventId?: string) {
  const controller = new AbortController();
  const headers: Record<string, string> = {
    Cookie: cookie,
    Accept: "text/event-stream",
    "X-Forwarded-For": newClientAddress(),
  };
  if (lastEventId) headers["Last-Event-ID"] = lastEventId;
  const response = await fetch(`${baseURL}/api/v1/vaults/${vaultId}/events`, {
    headers,
    signal: controller.signal,
  });
  const events: StreamEvent[] = [];
  let buffer = "";
  const pump = (async () => {
    if (!response.body) return;
    const decoder = new TextDecoder();
    try {
      for await (const chunk of response.body as unknown as AsyncIterable<Uint8Array>) {
        buffer += decoder.decode(chunk, { stream: true });
        let end: number;
        while ((end = buffer.indexOf("\n\n")) >= 0) {
          const block = buffer.slice(0, end);
          buffer = buffer.slice(end + 2);
          const fields = Object.fromEntries(
            block
              .split("\n")
              .filter((line) => line && !line.startsWith(":"))
              .map((line) => [line.slice(0, line.indexOf(":")), line.slice(line.indexOf(":") + 2)]),
          );
          if (fields.event) {
            events.push({ event: fields.event, id: fields.id, data: JSON.parse(fields.data) });
          }
        }
      }
    } catch {
      // aborted
    }
  })();
  return {
    status: response.status,
    contentType: response.headers.get("content-type"),
    events,
    /** Waits until `n` events arrived, at most `timeout` ms. */
    async waitFor(n: number, timeout = 2_000) {
      const until = Date.now() + timeout;
      while (events.length < n && Date.now() < until) await new Promise((r) => setTimeout(r, 20));
      return events;
    },
    async close() {
      controller.abort();
      await pump;
    },
  };
}

test.describe("Vaults — server rules, live stream and account rules @api", () => {
  test.beforeEach(async () => {
    await allure.epic("Scenarios");
    await allure.feature("Vaults");
  });

  test("08 Another account — a SuperAdmin included — can neither read, change nor delete a vault, and nothing changes", async ({
    browser,
    newApi,
  }) => {
    const admin = await adminApi(browser, await newApi());
    const owner = await apiOwner(browser, newApi, admin);
    const stranger = await apiOwner(browser, newApi, admin);
    const vault = await owner.createVault();
    const item = await owner.addItem(vault.id);
    const before = await (await owner.call("GET", `/api/v1/vaults/${vault.id}`)).json();
    const v = `/api/v1/vaults/${vault.id}`;
    const routes: [string, string, unknown?][] = [
      ["GET", v],
      [
        "PUT",
        v,
        { encName: randomPayload(40), expiresAt: new Date(Date.now() + HOUR).toISOString() },
      ],
      ["DELETE", v],
      ["GET", `${v}/events`],
      ["GET", `${v}/items/${item.id}`],
      ["POST", `${v}/items`, { id: randomUUID(), type: "text", encPayload: randomPayload() }],
      ["PUT", `${v}/items/${item.id}`, { baseRev: 1, encPayload: randomPayload() }],
      ["PUT", `${v}/items/order`, { itemIds: [item.id] }],
      ["DELETE", `${v}/items/${item.id}`],
    ];

    for (const [who, as] of [
      ["a standard member", stranger as OwnerApi],
      [
        "the SuperAdmin",
        new OwnerApi(await newApi({ clientAddress: newClientAddress() }), admin.cookie),
      ],
    ] as const) {
      await test.step(`${who}: every route answers 404, and the list is empty`, async () => {
        for (const [method, url, data] of routes) {
          const response = await as.call(method as "GET", url, data);
          expect(response.status(), `${who} ${method} ${url}`).toBe(404);
        }
        const list = await (await as.call("GET", "/api/v1/vaults")).json();
        expect(list.data.vaults.map((x: { id: string }) => x.id)).not.toContain(vault.id);
      });
    }

    await test.step("Without a session every route answers 401", async () => {
      const anonymous = await newApi({ clientAddress: newClientAddress() });
      for (const [method, url, data] of routes) {
        const response = await anonymous.fetch(url, { method, headers: CSRF, data });
        expect(response.status(), `${method} ${url}`).toBe(401);
      }
    });

    await test.step("The vault is exactly as it was", async () => {
      const after = await (await owner.call("GET", v)).json();
      expect(after.data.vault).toEqual(before.data.vault);
    });
  });

  test("09 A text over the limit and a 101st item are refused with a message carrying the limit", async ({
    browser,
    newApi,
  }) => {
    const owner = await apiOwner(browser, newApi);
    const vault = await owner.createVault();
    const items = `/api/v1/vaults/${vault.id}/items`;

    await test.step("A text item one byte over 4 MiB is refused", async () => {
      const response = await owner.call("POST", items, {
        id: randomUUID(),
        type: "text",
        encPayload: randomPayload(4 * MiB + 1),
      });
      expect(response.status()).toBe(422);
      expect(await response.json()).toMatchObject({
        code: "TEXT_TOO_LARGE",
        message: "A text block can hold at most 4 MiB.",
        data: { limit: 4 * MiB },
      });
    });

    await test.step("Exactly 4 MiB is accepted", async () => {
      await owner.addItem(vault.id, 4 * MiB);
    });

    await test.step("Up to 100 items are accepted; the 101st is refused", async () => {
      for (let batch = 0; batch < 99; batch += 11) {
        await Promise.all(
          Array.from({ length: Math.min(11, 99 - batch) }, () => owner.addItem(vault.id, 40)),
        );
      }
      const list = await (await owner.call("GET", "/api/v1/vaults")).json();
      expect(list.data.vaults[0]).toMatchObject({ id: vault.id, itemCount: 100 });
      const response = await owner.call("POST", items, {
        id: randomUUID(),
        type: "text",
        encPayload: randomPayload(40),
      });
      expect(response.status()).toBe(422);
      expect(await response.json()).toMatchObject({
        code: "TOO_MANY_ITEMS",
        message: "A vault can hold at most 100 items.",
        data: { limit: 100 },
      });
    });
  });

  test("10 A change made through one instance reaches an owner stream on another within a second, and a reconnect resumes from the stored seq", async ({
    browser,
    newApi,
  }) => {
    const owner = await apiOwner(browser, newApi);
    const vault = await owner.createVault();

    const stream = await test.step("Open the stream on the other instance", async () => {
      const opened = await openStream(PEER_URL, vault.id, owner.cookie);
      expect(opened.status).toBe(200);
      expect(opened.contentType).toBe("text/event-stream");
      const [hello] = await opened.waitFor(1);
      expect(hello).toMatchObject({ event: "hello", id: "1", data: { seq: 1, vaultId: vault.id } });
      return opened;
    });

    const item =
      await test.step("Add an item through the main instance: the peer stream tells within a second", async () => {
        const added = Date.now();
        const created = await owner.addItem(vault.id);
        const events = await stream.waitFor(2, 1_000);
        expect(Date.now() - added).toBeLessThan(1_000);
        expect(events[1]).toEqual({
          event: "item.upserted",
          id: "2",
          data: { vaultId: vault.id, seq: 2, type: "item.upserted", itemId: created.id },
        });
        expect(JSON.stringify(events)).not.toContain("encPayload");
        return created;
      });

    await test.step("Rename and delete the item: each change in seq order", async () => {
      const put = await owner.call("PUT", `/api/v1/vaults/${vault.id}`, {
        encName: randomPayload(40),
        expiresAt: vault.expiresAt,
      });
      expect(put.status()).toBe(200);
      expect(
        (await owner.call("DELETE", `/api/v1/vaults/${vault.id}/items/${item.id}`)).status(),
      ).toBe(200);
      const events = await stream.waitFor(4);
      expect(events.slice(2).map((e) => [e.event, e.data.seq])).toEqual([
        ["vault.updated", 3],
        ["item.deleted", 4],
      ]);
      await stream.close();
    });

    await test.step("While disconnected the vault moves on; the reconnect's hello carries the stored seq", async () => {
      await owner.addItem(vault.id);
      const again = await openStream(PEER_URL, vault.id, owner.cookie, "4");
      const [hello] = await again.waitFor(1);
      expect(hello).toMatchObject({ event: "hello", data: { seq: 5 } });
      expect((await owner.call("DELETE", `/api/v1/vaults/${vault.id}`)).status()).toBe(200);
      const events = await again.waitFor(2);
      expect(events[1]).toMatchObject({ event: "vault.gone", data: { vaultId: vault.id } });
      await again.close();
    });
  });

  test("11 An account that must change its password reaches only its own account routes until it does", async ({
    browser,
    newApi,
  }) => {
    const admin = await adminApi(browser, await newApi());

    for (const role of ["Standard", "SuperAdmin"] as const) {
      await test.step(`A ${role} created with a temporary password`, async () => {
        const api = await newApi({ clientAddress: newClientAddress() });
        const email = uniqueEmail(`temporary-${role.toLowerCase()}`);
        const { keys } = await admin.create(email, role);
        const cookie = await apiSignIn(api, email, keys.authKey);
        const as = new OwnerApi(api, cookie);
        const refused: [string, string, unknown?][] = [
          ["GET", "/api/v1/vaults"],
          ["POST", "/api/v1/vaults", randomVaultBody()],
          ["GET", `/api/v1/vaults/${randomUUID()}`],
          ["GET", `/api/v1/vaults/${randomUUID()}/events`],
          ["GET", "/api/v1/admin/users"],
          ["GET", "/api/v1/admin/settings"],
        ];
        for (const [method, url, data] of refused) {
          const response = await as.call(method as "GET", url, data);
          expect(response.status(), `${method} ${url}`).toBe(403);
          expect(await response.json()).toMatchObject({ code: "PASSWORD_CHANGE_REQUIRED" });
        }
        expect(
          await query(
            "SELECT 1 FROM vaults v JOIN users u ON u.id = v.owner_id WHERE u.email = $1",
            [email],
          ),
        ).toHaveLength(0);

        const me = await as.call("GET", "/api/v1/auth/me");
        expect(me.status()).toBe(200);
        expect((await me.json()).data.account.mustChangePassword).toBe(true);

        await settleTemporaryPassword(api, cookie, keys.authKey);
        expect((await as.call("GET", "/api/v1/vaults")).status()).toBe(200);
        expect((await as.call("POST", "/api/v1/vaults", randomVaultBody())).status()).toBe(201);
        expect((await as.call("GET", "/api/v1/admin/users")).status()).toBe(
          role === "SuperAdmin" ? 200 : 403,
        );
        expect((await as.call("POST", "/api/v1/auth/logout")).status()).toBe(200);
      });
    }
  });

  test("12 Resetting an account's password or deleting the account deletes its vaults", async ({
    browser,
    newApi,
  }) => {
    const admin = await adminApi(browser, await newApi());
    const countOf = async (email: string) => {
      const [row] = await query<{ vaults: string; items: string }>(
        `SELECT count(DISTINCT v.id) AS vaults, count(i.id) AS items
           FROM users u JOIN vaults v ON v.owner_id = u.id LEFT JOIN vault_items i ON i.vault_id = v.id
          WHERE u.email = $1`,
        [email],
      );
      return { vaults: Number(row.vaults), items: Number(row.items) };
    };
    const bystander = await apiOwner(browser, newApi, admin);
    const kept = await bystander.createVault();

    await test.step("A reset deletes the vaults: their key can never be opened again", async () => {
      const owner = await apiOwner(browser, newApi, admin);
      for (let i = 0; i < 2; i++) await owner.addItem((await owner.createVault()).id);
      expect(await countOf(owner.email)).toEqual({ vaults: 2, items: 2 });
      const { id } = await admin.user(owner.email);
      const reset = await admin.call(
        "POST",
        `/api/v1/admin/users/${id}/reset-password`,
        randomKeyMaterial(),
      );
      expect(reset.status()).toBe(200);
      expect(await countOf(owner.email)).toEqual({ vaults: 0, items: 0 });
    });

    await test.step("A deletion deletes them too", async () => {
      const owner = await apiOwner(browser, newApi, admin);
      await owner.addItem((await owner.createVault()).id);
      const { id } = await admin.user(owner.email);
      const vaultIds = (
        await query<{ id: string }>(
          "SELECT v.id FROM vaults v JOIN users u ON u.id = v.owner_id WHERE u.email = $1",
          [owner.email],
        )
      ).map((r) => r.id);
      expect(vaultIds).toHaveLength(1);
      expect((await admin.call("DELETE", `/api/v1/admin/users/${id}`)).status()).toBe(200);
      expect(await query("SELECT 1 FROM vaults WHERE id = ANY($1)", [vaultIds])).toHaveLength(0);
      expect(
        await query("SELECT 1 FROM vault_items WHERE vault_id = ANY($1)", [vaultIds]),
      ).toHaveLength(0);
    });

    await test.step("Another account's vault is untouched", async () => {
      expect((await bystander.call("GET", `/api/v1/vaults/${kept.id}`)).status()).toBe(200);
    });
  });

  test("13 Expiry rules on the server: 5 hours by default, never past the ceiling or in the past, and an expired vault is absent everywhere", async ({
    browser,
    newApi,
  }) => {
    const owner = await apiOwner(browser, newApi);
    const vault = await owner.createVault();
    const v = `/api/v1/vaults/${vault.id}`;
    const created = Date.parse(vault.createdAt);

    await test.step("Defaults: 5 hours, ceiling 7 days after creation", async () => {
      expect(Date.parse(vault.expiresAt) - created).toBe(5 * HOUR);
      expect(Date.parse(vault.maxExpiresAt) - created).toBe(168 * HOUR);
    });

    await test.step("Changed repeatedly, up to exactly the ceiling", async () => {
      for (const at of [created + 24 * HOUR, created + 2 * HOUR, Date.parse(vault.maxExpiresAt)]) {
        const response = await owner.call("PUT", v, {
          encName: vault.encName,
          expiresAt: new Date(at).toISOString(),
        });
        expect(response.status()).toBe(200);
        expect(Date.parse((await response.json()).data.vault.expiresAt)).toBe(at);
      }
    });

    await test.step("Past the ceiling, or in the past, is refused", async () => {
      const late = await owner.call("PUT", v, {
        encName: vault.encName,
        expiresAt: new Date(Date.parse(vault.maxExpiresAt) + 1000).toISOString(),
      });
      expect(late.status()).toBe(422);
      expect(await late.json()).toMatchObject({ code: "LIFETIME_TOO_LONG", data: { limit: 168 } });
      const past = await owner.call("PUT", v, {
        encName: vault.encName,
        expiresAt: new Date(Date.now() - 60_000).toISOString(),
      });
      expect(past.status()).toBe(422);
      expect(await past.json()).toMatchObject({ code: "EXPIRY_IN_PAST" });
      const tooLong = await owner.call(
        "POST",
        "/api/v1/vaults",
        randomVaultBody({ expiresInHours: 169 }),
      );
      expect(tooLong.status()).toBe(422);
    });

    await test.step("Once expired, every route treats the vault as absent", async () => {
      const item = await owner.addItem(vault.id);
      await query("UPDATE vaults SET expires_at = now() - interval '1 second' WHERE id = $1", [
        vault.id,
      ]);
      for (const [method, url, data] of [
        ["GET", v],
        [
          "PUT",
          v,
          { encName: vault.encName, expiresAt: new Date(Date.now() + HOUR).toISOString() },
        ],
        ["GET", `${v}/items/${item.id}`],
        ["PUT", `${v}/items/${item.id}`, { baseRev: 1, encPayload: randomPayload() }],
        ["GET", `${v}/events`],
        ["DELETE", v],
      ] as [string, string, unknown?][]) {
        expect((await owner.call(method as "GET", url, data)).status(), `${method} ${url}`).toBe(
          404,
        );
      }
      const list = await (await owner.call("GET", "/api/v1/vaults")).json();
      expect(list.data.vaults).toEqual([]);
    });
  });

  test("14 An item update needs its current revision, a reorder lists every item once, and a tag is never reused", async ({
    browser,
    newApi,
  }) => {
    const owner = await apiOwner(browser, newApi);
    const body = randomVaultBody();
    const created = await owner.call("POST", "/api/v1/vaults", body);
    const vault = (await created.json()).data.vault as { id: string };
    const a = await owner.addItem(vault.id);
    const b = await owner.addItem(vault.id);
    const v = `/api/v1/vaults/${vault.id}`;

    await test.step("The revision moves on; an update based on the old one conflicts", async () => {
      const ok = await owner.call("PUT", `${v}/items/${a.id}`, {
        baseRev: 1,
        encPayload: randomPayload(),
      });
      expect(ok.status()).toBe(200);
      expect((await ok.json()).data).toMatchObject({ item: { rev: 2 }, seq: 4 });
      const stale = await owner.call("PUT", `${v}/items/${a.id}`, {
        baseRev: 1,
        encPayload: randomPayload(),
      });
      expect(stale.status()).toBe(409);
      expect(await stale.json()).toMatchObject({ code: "REVISION_CONFLICT" });
    });

    await test.step("A reorder must list exactly the vault's items", async () => {
      const partial = await owner.call("PUT", `${v}/items/order`, { itemIds: [b.id] });
      expect(partial.status()).toBe(409);
      expect(await partial.json()).toMatchObject({ code: "ITEM_ORDER_MISMATCH" });
      const ok = await owner.call("PUT", `${v}/items/order`, { itemIds: [b.id, a.id] });
      expect(ok.status()).toBe(200);
      const vaultNow = (await (await owner.call("GET", v)).json()).data.vault;
      expect(vaultNow.items.map((i: { id: string }) => i.id)).toEqual([b.id, a.id]);
    });

    await test.step("Another vault with the same tag is refused: the browser draws another ID", async () => {
      const other = await apiOwner(browser, newApi);
      const response = await other.call(
        "POST",
        "/api/v1/vaults",
        randomVaultBody({ tag: body.tag }),
      );
      expect(response.status()).toBe(409);
      expect(await response.json()).toMatchObject({ code: "TAG_TAKEN" });
    });
  });
});
