package io.addp.cdc;

import java.io.IOException;
import java.net.InetAddress;
import java.net.InetSocketAddress;
import java.net.Socket;
import java.net.SocketAddress;
import java.util.concurrent.ConcurrentHashMap;
import java.security.PublicKey;
import javax.net.SocketFactory;

/** pgjdbc instantiates this factory with the capture binding as its socketFactoryArg. */
public final class PostgresSourceSocketFactory extends SocketFactory {
    private static final ConcurrentHashMap<String, SourceLease> sessions = new ConcurrentHashMap<>();
    private final String binding;

    public PostgresSourceSocketFactory(String binding) { this.binding = binding; }

    public static void attach(String binding, SourceLease lease) {
        if (!binding.equals(lease.binding())) throw new IllegalArgumentException("CDC binding mismatch");
        if (sessions.putIfAbsent(binding, lease) != null) throw new IllegalStateException("Capture already attached");
    }

    public static void detach(SourceLease lease) {
        lease.close();
        sessions.remove(lease.binding(), lease);
    }

    static SourceLease activate(String binding, PublicKey authority) {
        return sessions.compute(binding, (key, existing) ->
            existing == null || existing.closed() ? new SourceLease(authority, key) : existing);
    }

    static SourceLease lookup(String binding) {
        return sessions.get(binding);
    }

    @Override public Socket createSocket() throws IOException {
        SourceLease lease = sessions.get(binding);
        if (lease == null) throw new IOException("No live authorization for this CDC source");
        return lease.socket();
    }

    private Socket connected(SocketAddress remote, SocketAddress local) throws IOException {
        Socket socket = createSocket();
        try {
            if (local != null) socket.bind(local);
            socket.connect(remote);
            return socket;
        } catch (IOException | RuntimeException failure) {
            socket.close();
            throw failure;
        }
    }

    @Override public Socket createSocket(String host, int port) throws IOException {
        return connected(new InetSocketAddress(host,port), null);
    }
    @Override public Socket createSocket(InetAddress host, int port) throws IOException {
        return connected(new InetSocketAddress(host,port), null);
    }
    @Override public Socket createSocket(String host, int port, InetAddress localHost, int localPort) throws IOException {
        return connected(new InetSocketAddress(host,port),new InetSocketAddress(localHost,localPort));
    }
    @Override public Socket createSocket(InetAddress host, int port, InetAddress localHost, int localPort) throws IOException {
        return connected(new InetSocketAddress(host,port),new InetSocketAddress(localHost,localPort));
    }
}
