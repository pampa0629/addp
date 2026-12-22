import java.io.BufferedReader;
import java.io.InputStreamReader;
import java.security.cert.CertPathValidatorException;
import java.sql.DriverManager;
import java.sql.SQLException;

// Use the same driver, URL and user as the Worker. A network failure is not a certificate rejection.
public final class DorisTls {
    public static void main(String[] args) throws Exception {
        Class.forName("com.mysql.cj.jdbc.Driver");
        String password = new BufferedReader(new InputStreamReader(System.in)).readLine();
        try (var connection = DriverManager.getConnection(args[0], "reader", password);
                var statement = connection.createStatement();
                var rows = statement.executeQuery("SELECT 1")) {
            if (!rows.next() || rows.getInt(1) != 1 || rows.next()) {
                throw new IllegalStateException("unexpected control result");
            }
            System.out.println("verified");
        }
        catch (SQLException failure) {
            for (Throwable cause = failure; cause != null; cause = cause.getCause()) {
                if (cause instanceof CertPathValidatorException) {
                    System.out.println("untrusted certificate");
                    return;
                }
            }
            throw failure;
        }
    }
}
