import io.addp.cdc.SourceLease;
import io.addp.cdc.PostgresSourceSocketFactory;
import java.io.*;
import java.net.*;
import java.nio.charset.StandardCharsets;
import java.nio.file.*;
import java.security.*;
import java.security.spec.X509EncodedKeySpec;
import java.time.Instant;
import java.util.Base64;

/** Hosted drives the production receiver with an actual System decision. */
public final class SourceLeaseProbe {
    static void rejected(Action action) throws Exception {
        try { action.run(); } catch (IOException | GeneralSecurityException expected) { return; }
        throw new AssertionError("Expected receiver rejection");
    }
    interface Action { void run() throws Exception; }

    public static void main(String[] args) throws Exception {
        String pem = Files.readString(Path.of(args[0]), StandardCharsets.US_ASCII);
        byte[] der = Base64.getMimeDecoder().decode(pem.replace("-----BEGIN PUBLIC KEY-----","")
                                                      .replace("-----END PUBLIC KEY-----",""));
        PublicKey publicKey = KeyFactory.getInstance("Ed25519").generatePublic(new X509EncodedKeySpec(der));
        try (SourceLease lease = new SourceLease(publicKey, args[1]);
             BufferedReader commands = new BufferedReader(new InputStreamReader(System.in, StandardCharsets.US_ASCII));
             ServerSocket server = new ServerSocket(0, 1, InetAddress.getLoopbackAddress())) {
            PostgresSourceSocketFactory factory = new PostgresSourceSocketFactory(args[1]);
            rejected(factory::createSocket);
            PostgresSourceSocketFactory.attach(args[1], lease);
            rejected(factory::createSocket);
            System.out.println(lease.challenge());
            String assertion = commands.readLine();
            String[] parts = assertion.split("\\.");
            byte[] sig = Base64.getUrlDecoder().decode(parts[2]);
            sig[0] ^= 1;
            rejected(() -> lease.accept(parts[0]+"."+parts[1]+"."+Base64.getUrlEncoder().withoutPadding().encodeToString(sig)));
            lease.accept(assertion);
            rejected(() -> lease.accept(assertion));
            try (Socket client = factory.createSocket()) {
                client.connect(server.getLocalSocketAddress());
                try (Socket peer = server.accept()) {
                    peer.setSoTimeout(61000);
                    client.getOutputStream().write(1);
                    if (peer.getInputStream().read() != 1) throw new AssertionError("No authorized connection");
                    System.out.println("connected");
                    if (args[2].equals("shortened")) {
                        System.out.println(lease.challenge());
                        String shortened = commands.readLine();
                        rejected(() -> lease.accept(shortened));
                    }
                    if (args[2].equals("renew")) {
                        System.out.println(lease.challenge());
                        lease.accept(commands.readLine());
                        lease.challenge();
                        System.out.println("awaiting-renewal");
                        if (!"check-socket".equals(commands.readLine())) throw new AssertionError("Missing socket check");
                        client.getOutputStream().write(2);
                        if (peer.getInputStream().read() != 2) throw new AssertionError("Renewed connection lost");
                        System.out.println("still-connected");
                    }
                    if (!args[2].equals("verify")) {
                        if (peer.getInputStream().read() != -1) throw new AssertionError("Peer failed to observe close");
                        // Hosted consumes stdout. Timestamp the actual peer observation before
                        // any reconnect or replay checks, independently of the Go reader.
                        System.err.println("CDC peer EOF at " + Instant.now());
                        rejected(factory::createSocket);
                        System.err.println("CDC socket reopen rejected at " + Instant.now());
                    }
                }
            }
            PostgresSourceSocketFactory.detach(lease);
            rejected(factory::createSocket);
            try (SourceLease fresh = new SourceLease(publicKey,args[1])) {
                fresh.challenge();
                rejected(() -> fresh.accept(assertion));
                rejected(fresh::socket);
            }
            System.err.println("CDC restart replay and fresh socket rejected at " + Instant.now());
            System.out.println("passed");
        }
    }
}
