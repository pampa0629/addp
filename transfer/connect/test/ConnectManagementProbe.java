import com.fasterxml.jackson.jakarta.rs.json.JacksonJsonProvider;
import io.addp.cdc.ConnectManagementAccess;
import jakarta.ws.rs.GET;
import jakarta.ws.rs.PUT;
import jakarta.ws.rs.Path;
import jakarta.ws.rs.Produces;
import jakarta.ws.rs.core.Configurable;
import jakarta.ws.rs.core.MediaType;
import jakarta.ws.rs.core.Response;
import jakarta.ws.rs.core.SecurityContext;
import java.io.ByteArrayOutputStream;
import java.net.URI;
import java.nio.charset.StandardCharsets;
import java.util.Base64;
import java.util.List;
import java.util.Map;
import org.apache.kafka.connect.health.ConnectClusterState;
import org.apache.kafka.connect.rest.ConnectRestExtensionContext;
import org.apache.kafka.connect.runtime.rest.entities.ConnectorStateInfo;
import org.apache.kafka.connect.runtime.rest.entities.ConnectorType;
import org.glassfish.jersey.internal.MapPropertiesDelegate;
import org.glassfish.jersey.server.ApplicationHandler;
import org.glassfish.jersey.server.ContainerRequest;
import org.glassfish.jersey.server.ResourceConfig;

public final class ConnectManagementProbe {
    private static final URI BASE = URI.create("http://localhost/");
    private static final String CAPTURE = "connectors/addp-cdc-00112233445566778899aabbccddeeff-g1";
    private static final String CONTROL = "addp-transfer:transfer-fixture";
    private static final String OPERATOR = "addp-cdc-operator:operator-fixture";
    private static int stopCount;

    @Path("connectors/{name}")
    @Produces(MediaType.APPLICATION_JSON)
    public static class Connector {
        @GET @Path("status")
        public ConnectorStateInfo status() {
            var connector = new ConnectorStateInfo.ConnectorState("FAILED", "worker", "source-password", "1");
            var task = new ConnectorStateInfo.TaskState(0, "FAILED", "worker", "task-secret", "1");
            return new ConnectorStateInfo("fixture", connector, List.of(task), ConnectorType.SOURCE);
        }

        @GET @Path("config")
        public Map<String, String> config() {
            return Map.of("database.password", "source-password");
        }

        @PUT @Path("config")
        public Response reconfigure() { return Response.ok().build(); }

        @PUT @Path("stop")
        public Response stop() {
            stopCount++;
            return Response.noContent().build();
        }

        @PUT @Path("resume")
        public Response resume() { return Response.accepted().build(); }
    }

    public static void main(String[] args) throws Exception {
        var config = new ResourceConfig(Connector.class).register(JacksonJsonProvider.class);
        var extension = new ConnectManagementAccess();
        try {
            extension.configure(Map.of("connect.protocol", "sessioned", "listeners", "http://localhost:8083",
                "rest.advertised.listener", "http"));
            throw new AssertionError("Connect management accepted an HTTP listener");
        } catch (IllegalArgumentException expected) { }
        extension.configure(Map.of("connect.protocol", "sessioned", "listeners", "https://localhost:8083",
            "rest.advertised.listener", "https"));
        extension.register(new ConnectRestExtensionContext() {
            @Override public Configurable<? extends Configurable<?>> configurable() { return config; }
            @Override public ConnectClusterState clusterState() { throw new UnsupportedOperationException(); }
        });
        var app = new ApplicationHandler(config);
        expect(app, "GET", CAPTURE + "/status", null, 401);
        expect(app, "GET", CAPTURE + "/status", "addp-cdc-operator:wrong", 401);
        expect(app, "GET", CAPTURE + "/status", "unassigned:unassigned-fixture", 403);
        String status = expect(app, "GET", CAPTURE + "/status", OPERATOR, 200);
        if (!status.contains("\"id\":0") || !status.contains("\"state\":\"FAILED\"") ||
            status.contains("source-password") || status.contains("task-secret") || status.contains("trace")) {
            throw new AssertionError("Operator status did not apply the state-only projection");
        }
        expect(app, "GET", CAPTURE + "/config", OPERATOR, 403);
        expect(app, "PUT", CAPTURE + "/config", OPERATOR, 403);
        expect(app, "PUT", CAPTURE + "/resume", OPERATOR, 403);
        expect(app, "PUT", "connectors/unrelated/stop", OPERATOR, 403);
        expect(app, "PUT", CAPTURE + "/stop", OPERATOR, 204);
        if (stopCount != 1) throw new AssertionError("Operator did not reach the stop handler once");
        expect(app, "GET", CAPTURE + "/config", CONTROL, 200);
        expect(app, "PUT", CAPTURE + "/config", CONTROL, 200);
        expect(app, "PUT", CAPTURE + "/resume", CONTROL, 202);
        System.out.println("Connect authentication, state projection, stop and configuration restrictions passed");
    }

    private static String expect(ApplicationHandler app, String method, String path, String credential, int expected)
        throws Exception {
        SecurityContext anonymous = new SecurityContext() {
            @Override public java.security.Principal getUserPrincipal() { return null; }
            @Override public boolean isUserInRole(String role) { return false; }
            @Override public boolean isSecure() { return false; }
            @Override public String getAuthenticationScheme() { return null; }
        };
        var request = new ContainerRequest(BASE, BASE.resolve(path), method, anonymous,
            new MapPropertiesDelegate(), app.getConfiguration());
        if (credential != null) {
            request.header("Authorization", "Basic " +
                Base64.getEncoder().encodeToString(credential.getBytes(StandardCharsets.US_ASCII)));
        }
        try (var output = new ByteArrayOutputStream()) {
            var response = app.apply(request, output).get();
            if (response.getStatus() != expected) {
                throw new AssertionError(method + " " + path + ": expected " + expected + ", got " + response.getStatus());
            }
            return output.toString(StandardCharsets.UTF_8);
        }
    }
}
