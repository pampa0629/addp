package io.addp.cdc;

import jakarta.ws.rs.Priorities;
import jakarta.ws.rs.container.ContainerRequestContext;
import jakarta.ws.rs.container.ContainerRequestFilter;
import jakarta.ws.rs.container.ContainerResponseContext;
import jakarta.ws.rs.container.ContainerResponseFilter;
import jakarta.ws.rs.core.MediaType;
import jakarta.ws.rs.core.Response;
import java.security.KeyFactory;
import java.security.Principal;
import java.security.PublicKey;
import java.security.spec.X509EncodedKeySpec;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.Base64;
import java.util.Collection;
import java.util.Map;
import java.util.regex.Pattern;
import javax.security.auth.login.Configuration;
import org.apache.kafka.common.utils.AppInfoParser;
import org.apache.kafka.connect.rest.ConnectRestExtension;
import org.apache.kafka.connect.rest.ConnectRestExtensionContext;
import org.apache.kafka.connect.rest.basic.auth.extension.JaasBasicAuthFilter;
import org.apache.kafka.connect.runtime.rest.entities.ConnectorStateInfo;

/** Restricts the Kafka-authenticated management identities on every Connect node. */
public final class ConnectManagementAccess implements ConnectRestExtension {
    private static final Pattern CDC_NAME = Pattern.compile("addp-cdc-[0-9a-f]{32}-g[1-9a-z][0-9a-z]*");
    private static final Pattern CDC_ACTION = Pattern.compile("connectors/" + CDC_NAME.pattern() + "/(status|stop)");
    private static final Pattern CONNECT_INTERNAL = Pattern.compile("connectors/[^/]+/(tasks|fence)");
    private static final String OPERATOR_REQUEST = ConnectManagementAccess.class.getName() + ".operator";

    private PublicKey sourceAuthority;

    @Override
    public void configure(Map<String, ?> configs) {
        if (!"sessioned".equals(configs.get("connect.protocol"))) {
            throw new IllegalArgumentException("Connect management requires the sessioned protocol");
        }
        if (!(configs.get("listeners") instanceof String listeners) || listeners.isBlank() ||
            !java.util.Arrays.stream(listeners.split(",", -1)).allMatch(listener -> listener.strip().startsWith("https://")) ||
            !"https".equals(configs.get("rest.advertised.listener"))) {
            throw new IllegalArgumentException("Connect management requires HTTPS for both clients and Connect peers");
        }
        Object path = configs.get("addp.cdc.source.public.key.file");
        if (path instanceof String keyFile && !keyFile.isBlank()) {
            try {
                String key = Files.readString(Path.of(keyFile));
                byte[] data = Base64.getMimeDecoder().decode(
                    key.replace("-----BEGIN PUBLIC KEY-----", "").replace("-----END PUBLIC KEY-----", ""));
                sourceAuthority = KeyFactory.getInstance("Ed25519").generatePublic(new X509EncodedKeySpec(data));
            } catch (Exception invalid) {
                throw new IllegalArgumentException("Invalid CDC source signing public key", invalid);
            }
        }
    }

    @Override
    public void register(ConnectRestExtensionContext context) {
        Configuration jaas = Configuration.getConfiguration();
        if (jaas.getAppConfigurationEntry("KafkaConnect") == null) {
            throw new IllegalArgumentException("Connect management requires a KafkaConnect JAAS context");
        }
        context.configurable().register(new JaasBasicAuthFilter(jaas), Priorities.AUTHENTICATION);
        if (sourceAuthority != null) context.configurable().register(new ConnectSourceAuthorization(sourceAuthority));
        Rules rules = new Rules();
        context.configurable().register(rules,
            Map.of(ContainerRequestFilter.class, Priorities.AUTHORIZATION,
                   ContainerResponseFilter.class, Priorities.AUTHORIZATION));
    }

    @Override public String version() { return AppInfoParser.getVersion(); }

    @Override public void close() {}

    private static final class Rules implements ContainerRequestFilter, ContainerResponseFilter {
        @Override
        public void filter(ContainerRequestContext request) {
            String path = request.getUriInfo().getPath(false);
            String method = request.getMethod();
            Principal principal = request.getSecurityContext().getUserPrincipal();
            if (principal == null && CONNECT_INTERNAL.matcher(path).matches() &&
                (("POST".equals(method) && path.endsWith("/tasks")) ||
                 ("PUT".equals(method) && path.endsWith("/fence")))) {
                // The native internal resource verifies the Kafka Connect session signature.
                return;
            }
            if (principal != null && "addp-transfer".equals(principal.getName())) {
                return;
            }
            boolean list = "GET".equals(method) && "connectors".equals(path)
                && request.getUriInfo().getRequestUri().getRawQuery() == null;
            boolean action = CDC_ACTION.matcher(path).matches() &&
                (("GET".equals(method) && path.endsWith("/status")) ||
                 ("PUT".equals(method) && path.endsWith("/stop") && !request.hasEntity()));
            if (principal != null && "addp-cdc-operator".equals(principal.getName()) && (list || action)) {
                request.setProperty(OPERATOR_REQUEST, true);
                return;
            }
            request.abortWith(Response.status(Response.Status.FORBIDDEN).build());
        }

        @Override
        public void filter(ContainerRequestContext request, ContainerResponseContext response) {
            if (request.getProperty(OPERATOR_REQUEST) == null || !response.hasEntity()) {
                return;
            }
            if (response.getStatus() == 200 && response.getEntity() instanceof Collection<?> connectors &&
                "connectors".equals(request.getUriInfo().getPath(false))) {
                var names = connectors.stream().filter(String.class::isInstance).map(String.class::cast)
                    .filter(name -> CDC_NAME.matcher(name).matches()).toList();
                response.setEntity(names, null, MediaType.APPLICATION_JSON_TYPE);
            } else if (response.getStatus() == 200 && response.getEntity() instanceof ConnectorStateInfo status) {
                var tasks = status.tasks().stream()
                    .map(task -> Map.of("id", task.id(), "state", task.state()))
                    .toList();
                response.setEntity(Map.of("name", status.name(), "state", status.connector().state(), "tasks", tasks),
                    null, MediaType.APPLICATION_JSON_TYPE);
            } else {
                response.setEntity(null);
            }
        }
    }
}
