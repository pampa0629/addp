package io.trino.plugin.mysql;

import com.google.inject.Inject;
import io.airlift.configuration.ConfigurationAwareModule;
import io.airlift.slice.Slices;
import io.trino.plugin.base.mapping.IdentifierMapping;
import io.trino.plugin.jdbc.BaseJdbcConfig;
import io.trino.plugin.jdbc.ColumnMapping;
import io.trino.plugin.jdbc.ConnectionFactory;
import io.trino.plugin.jdbc.JdbcColumnHandle;
import io.trino.plugin.jdbc.JdbcPlugin;
import io.trino.plugin.jdbc.JdbcSplit;
import io.trino.plugin.jdbc.JdbcStatisticsConfig;
import io.trino.plugin.jdbc.JdbcTableHandle;
import io.trino.plugin.jdbc.JdbcTypeHandle;
import io.trino.plugin.jdbc.ObjectReadFunction;
import io.trino.plugin.jdbc.ObjectWriteFunction;
import io.trino.plugin.jdbc.PredicatePushdownController;
import io.trino.plugin.jdbc.PreparedQuery;
import io.trino.plugin.jdbc.QueryBuilder;
import io.trino.plugin.jdbc.StarRocksRead;
import io.trino.plugin.jdbc.logging.RemoteQueryModifier;
import io.trino.spi.connector.ConnectorSession;
import io.trino.spi.type.Type;
import io.trino.spi.type.TypeManager;

import java.nio.ByteBuffer;
import java.nio.ByteOrder;
import java.sql.Connection;
import java.sql.PreparedStatement;
import java.sql.SQLException;
import java.sql.SQLFeatureNotSupportedException;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Optional;

// Keep the 484 connector module, including its connection factory and session settings.
public final class MySqlPlugin extends JdbcPlugin
{
    public MySqlPlugin()
    {
        super("mysql", () -> ConfigurationAwareModule.combine(
                new MySqlClientModule(),
                binder -> binder.bind(MySqlClient.class).to(SpatialClient.class)));
    }

    public static final class SpatialClient extends MySqlClient
    {
        private final ColumnMapping geometry;

        @Inject
        public SpatialClient(BaseJdbcConfig config, JdbcStatisticsConfig statistics, ConnectionFactory connections,
                QueryBuilder queries, TypeManager types, IdentifierMapping identifiers, RemoteQueryModifier modifier)
        {
            super(config, statistics, connections, queries, types, identifiers, modifier);
            Type type = types.fromSqlType("Geometry");
            geometry = geometryMapping(type, type.getJavaType());
        }

        @Override
        public PreparedStatement buildSql(ConnectorSession session, Connection connection, JdbcSplit split,
                JdbcTableHandle table, List<JdbcColumnHandle> columns) throws SQLException
        {
            String prefix = StarRocksRead.prefix(connection);
            if (prefix == null) {
                return super.buildSql(session, connection, split, table, columns);
            }
            var remote = table.getRequiredNamedRelation().getRemoteTableName();
            String tablets = StarRocksRead.tablets(prefix, remote);
            PreparedQuery query = prepareQuery(session, connection, table, Optional.empty(), columns, Map.of(), Optional.of(split));
            String from = " FROM " + quoted(remote);
            int pos = query.query().indexOf(from);
            if (pos < 0 || pos != query.query().lastIndexOf(from)) {
                throw new SQLException("ambiguous StarRocks relation");
            }
            int end = pos + from.length();
            return queryBuilder.prepareStatement(this, session, connection,
                    query.transformQuery(sql -> sql.substring(0, end) + " TABLET(" + tablets + ")" + sql.substring(end)),
                    Optional.of(columns.size()));
        }

        @Override
        public Optional<ColumnMapping> toColumnMapping(ConnectorSession session, Connection connection, JdbcTypeHandle handle)
        {
            return switch (handle.jdbcTypeName().orElse("").toUpperCase(Locale.ROOT)) {
                case "GEOMETRY", "POINT", "LINESTRING", "POLYGON", "MULTIPOINT", "MULTILINESTRING", "MULTIPOLYGON", "GEOMETRYCOLLECTION" ->
                        Optional.of(geometry);
                default -> super.toColumnMapping(session, connection, handle);
            };
        }

        private static <T> ColumnMapping geometryMapping(Type type, Class<T> javaType)
        {
            return ColumnMapping.objectMapping(type,
                    ObjectReadFunction.of(javaType, (result, column) -> {
                        // Connector/J exposes MySQL's little-endian [SRID][WKB].
                        // Reorder only the header to [byte order][type | SRID flag][SRID].
                        byte[] bytes = result.getBytes(column);
                        if (bytes.length < 9 || bytes[4] != 1) {
                            throw new SQLException("Invalid MySQL geometry header");
                        }
                        ByteBuffer header = ByteBuffer.wrap(bytes).order(ByteOrder.LITTLE_ENDIAN);
                        int srid = header.getInt(0);
                        int shape = header.getInt(5);
                        header.put((byte) 1).putInt(shape | 0x20000000).putInt(srid);
                        var builder = type.createBlockBuilder(null, 1);
                        type.writeSlice(builder, Slices.wrappedBuffer(bytes));
                        return javaType.cast(type.getObject(builder.build(), 0));
                    }),
                    ObjectWriteFunction.of(javaType, (statement, index, value) -> {
                        throw new SQLFeatureNotSupportedException("MySQL geometry is read-only");
                    }),
                    PredicatePushdownController.DISABLE_PUSHDOWN);
        }
    }
}
