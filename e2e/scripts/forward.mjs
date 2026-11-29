// Exposes the app on localhost inside the e2e container. Browsers treat localhost as a secure
// context, which WebCrypto requires, exactly as on a developer machine; the e2e network itself has
// no route out.
import net from "node:net";

const routes = [[5600, "api", 8080]];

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
console.log("e2e: app forwarded on localhost:5600");
