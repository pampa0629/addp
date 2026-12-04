package io.addp.cdc;

import java.io.IOException;
import java.net.Socket;
import java.nio.charset.StandardCharsets;
import java.security.GeneralSecurityException;
import java.security.PublicKey;
import java.security.Signature;
import java.time.Duration;
import java.time.Instant;
import java.util.Base64;
import java.util.HashSet;
import java.util.Set;
import java.util.UUID;
import java.util.concurrent.ScheduledFuture;
import java.util.concurrent.ScheduledThreadPoolExecutor;
import java.util.concurrent.TimeUnit;
import java.util.regex.Matcher;
import java.util.regex.Pattern;

/** Holds the source sockets admitted under one capture binding and one live receiver. */
public final class SourceLease implements AutoCloseable {
    private static final String HEADER = Base64.getUrlEncoder().withoutPadding().encodeToString(
        "{\"alg\":\"EdDSA\",\"typ\":\"addp-cdc-source+jws\"}".getBytes(StandardCharsets.US_ASCII));
    // System emits this closed JWS profile in a fixed order. No JSON escapes occur in these three fields.
    private static final Pattern CLAIMS = Pattern.compile(
        "\\{\"binding\":\"([0-9a-f]{64})\",\"challenge\":\"([0-9a-f-]{36})\",\"checked_at\":\"([0-9T:.Z-]{20,30})\",\"expires_at\":\"([0-9T:.Z-]{20,30})\"\\}");
    private static final ScheduledThreadPoolExecutor TIMER = new ScheduledThreadPoolExecutor(1, task -> {
        Thread thread = new Thread(task, "cdc-source-deadline");
        thread.setDaemon(true);
        return thread;
    });
    static { TIMER.setRemoveOnCancelPolicy(true); }

    private final PublicKey authority;
    private final String binding;
    private final Set<Socket> sockets = new HashSet<>();
    private String pendingChallenge;
    private long challengedAt;
    private Instant deadline;
    private long monotonicDeadline;
    private ScheduledFuture<?> alarm;
    private boolean closed;

    public SourceLease(PublicKey authority, String binding) {
        if (!binding.matches("[0-9a-f]{64}")) throw new IllegalArgumentException("Invalid capture binding");
        this.authority = authority;
        this.binding = binding;
    }

    String binding() { return binding; }

    public synchronized String challenge() throws IOException {
        checkLive();
        challengedAt = System.nanoTime();
        pendingChallenge = UUID.randomUUID().toString();
        return pendingChallenge;
    }

    public synchronized void accept(String assertion) throws IOException, GeneralSecurityException {
        checkLive();
        String[] parts = assertion.length() <= 1024 ? assertion.split("\\.", -1) : new String[0];
        if (pendingChallenge == null || parts.length != 3 || !HEADER.equals(parts[0])) {
            throw new IOException("Unexpected CDC assertion");
        }
        Signature verifier = Signature.getInstance("Ed25519");
        verifier.initVerify(authority);
        verifier.update((parts[0] + "." + parts[1]).getBytes(StandardCharsets.US_ASCII));
        Base64.Decoder decoder = Base64.getUrlDecoder();
        if (!verifier.verify(decoder.decode(parts[2]))) throw new IOException("Invalid CDC signature");
        Matcher claims = CLAIMS.matcher(new String(decoder.decode(parts[1]), StandardCharsets.US_ASCII));
        if (!claims.matches() || !binding.equals(claims.group(1)) || !pendingChallenge.equals(claims.group(2))) {
            throw new IOException("CDC assertion belongs to another binding or challenge");
        }
        Instant checked = Instant.parse(claims.group(3));
        Instant expiry = Instant.parse(claims.group(4));
        long monotonicNow = System.nanoTime();
        Duration remaining = Duration.between(Instant.now(), expiry);
        Duration issued = Duration.between(checked, expiry);
        if (issued.compareTo(Duration.ofMinutes(1)) > 0) throw new IOException("CDC authorization exceeds one minute");
        // The database checked this request after the challenge was generated. Even a slow
        // receiver clock or delayed delivery cannot add time to the database's decision.
        Duration monotonicRemaining = issued.minusNanos(monotonicNow - challengedAt);
        if (monotonicRemaining.compareTo(remaining) < 0) remaining = monotonicRemaining;
        if (remaining.compareTo(Duration.ofSeconds(1)) <= 0) {
            close();
            throw new IOException("CDC authorization reached its cutoff");
        }
        checkLive();
        pendingChallenge = null;
        // Leave the observed one-second budget for the peer to see the socket close.
        deadline = expiry.minusSeconds(1);
        long usable = remaining.minusSeconds(1).toNanos();
        monotonicDeadline = monotonicNow + usable;
        if (alarm != null) alarm.cancel(false);
        long armed = monotonicDeadline;
        alarm = TIMER.schedule(() -> expire(armed), Math.max(0L, armed - System.nanoTime()), TimeUnit.NANOSECONDS);
    }

    private synchronized void expire(long armed) {
        if (monotonicDeadline == armed) close();
    }

    private void checkLive() throws IOException {
        if (deadline != null && (!Instant.now().isBefore(deadline) || System.nanoTime() - monotonicDeadline >= 0)) close();
        if (closed) throw new IOException("CDC source authorization ended");
    }

    synchronized boolean closed() {
        try { checkLive(); } catch (IOException expired) { return true; }
        return false;
    }

    public synchronized Socket socket() throws IOException {
        checkLive();
        if (deadline == null) throw new IOException("CDC source authorization required");
        Socket socket = new Socket();
        sockets.removeIf(Socket::isClosed);
        sockets.add(socket);
        return socket;
    }

    @Override public synchronized void close() {
        closed = true;
        pendingChallenge = null;
        if (alarm != null) alarm.cancel(false);
        for (Socket socket : sockets) {
            try { socket.close(); } catch (IOException ignored) { /* Close the remaining sockets too. */ }
        }
        sockets.clear();
    }
}
