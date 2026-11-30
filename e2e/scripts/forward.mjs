// Exposes the app on localhost inside the e2e container. Browsers treat localhost as a secure
// context, which WebCrypto requires, exactly as on a developer machine; the e2e network itself has
// no route out. Each connection resolves its target afresh, so an instance restarted under a
// scenario (a new address) is reached again as soon as it is back.
import net from "node:net";

const routes = [
  [5600, "api", 8080], // the main instance (BASE_URL)
  [5610, "api-peer", 8080], // the second instance of the same schema
  [5620, "proxy", 8080], // the round-robin proxy over both
];

for (const [port, host, target] of routes) {
  net
    .createServer((client) => {
      const upstream = net.connect(target, host);
      client.pipe(upstream).pipe(client);
      client.on("error", () => upstream.destroy());
      upstream.on("error", () => client.destroy());
    })
    .listen(port, "127.0.0.1");
}
console.log("e2e: app forwarded on localhost:5600 (api), :5610 (api-peer), :5620 (proxy)");
