package io.addp.cdc;

import jakarta.ws.rs.Consumes;
import jakarta.ws.rs.DELETE;
import jakarta.ws.rs.POST;
import jakarta.ws.rs.Path;
import jakarta.ws.rs.PathParam;
import jakarta.ws.rs.Produces;
import jakarta.ws.rs.WebApplicationException;
import jakarta.ws.rs.core.MediaType;
import jakarta.ws.rs.core.Response;
import java.io.IOException;
import java.security.GeneralSecurityException;
import java.security.PublicKey;
import java.util.Map;

/** Only the authenticated Transfer controller can exchange capture challenges. */
@Path("/addp/cdc-source/{binding:[0-9a-f]{64}}")
public final class ConnectSourceAuthorization {
    private final PublicKey authority;

    ConnectSourceAuthorization(PublicKey authority) {
        this.authority = authority;
    }

    @POST @Path("/activate")
    @Produces(MediaType.APPLICATION_JSON)
    public Map<String, String> activate(@PathParam("binding") String binding) {
        return challenge(PostgresSourceSocketFactory.activate(binding, authority));
    }

    @POST @Path("/challenge")
    @Produces(MediaType.APPLICATION_JSON)
    public Map<String, String> renew(@PathParam("binding") String binding) {
        return challenge(PostgresSourceSocketFactory.lookup(binding));
    }

    private static Map<String, String> challenge(SourceLease lease) {
        if (lease == null) throw new WebApplicationException(404);
        try {
            return Map.of("challenge", lease.challenge());
        } catch (IOException expired) {
            throw new WebApplicationException(409);
        }
    }

    @POST @Path("/assertion") @Consumes(MediaType.APPLICATION_JSON)
    public Response accept(@PathParam("binding") String binding, Map<String, String> body) {
        String assertion = body == null ? null : body.get("assertion");
        if (assertion == null) throw new WebApplicationException(400);
        var lease = PostgresSourceSocketFactory.lookup(binding);
        if (lease == null) throw new WebApplicationException(404);
        try {
            lease.accept(assertion);
        } catch (IOException | GeneralSecurityException | IllegalArgumentException refused) {
            throw new WebApplicationException(409);
        }
        return Response.noContent().build();
    }

    @DELETE
    public Response stop(@PathParam("binding") String binding) {
        var lease = PostgresSourceSocketFactory.lookup(binding);
        if (lease != null) PostgresSourceSocketFactory.detach(lease);
        return Response.noContent().build();
    }
}
