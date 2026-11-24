package org.rk3566.fieldnet;

import android.net.*;
import android.system.Os;
import java.io.*;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.util.Arrays;
import java.util.concurrent.TimeUnit;
import org.json.JSONObject;

public final class Broker {
    static final String SOCKET = "org.rk3566.fieldnet.config.v1";
    static final String PACKAGE = "org.rk3566.fieldnet";
    static final String TRUSTED_APK = "/data/vendor/field-network/bin/fieldnet.apk";

    private static byte[] digest(String path) throws Exception {
        MessageDigest hash = MessageDigest.getInstance("SHA-256");
        try (InputStream stream = new FileInputStream(path)) {
            byte[] buffer = new byte[8192];
            int n;
            while ((n = stream.read(buffer)) != -1) hash.update(buffer, 0, n);
        }
        return hash.digest();
    }

    private static boolean authorized(int uid, byte[] pinned) throws Exception {
        if (uid < 10000 || uid >= 100000) return false;
        if (Os.stat("/data/user/0/" + PACKAGE).st_uid != uid) return false;
        Process pm = new ProcessBuilder("/system/bin/cmd", "package", "path", "--user", "0", PACKAGE).start();
        try {
            if (!pm.waitFor(3, TimeUnit.SECONDS) || pm.exitValue() != 0) return false;
            String path = new String(Store.limited(pm.getInputStream()), StandardCharsets.UTF_8).trim();
            if (!path.startsWith("package:/") || path.contains("\n") || path.contains("\r")) return false;
            return MessageDigest.isEqual(pinned, digest(path.substring("package:".length())));
        } finally { pm.destroyForcibly(); }
    }

    static JSONObject transact(String op, String input) throws Exception {
        try (LocalSocket socket = new LocalSocket()) {
            socket.connect(new LocalSocketAddress(SOCKET));
            socket.setSoTimeout(8000);
            Config.require(socket.getPeerCredentials().getUid() == 0, "Untrusted configuration service");
            socket.getOutputStream().write(new JSONObject().put("op", op).put("input", input)
                    .toString().getBytes(StandardCharsets.UTF_8));
            socket.shutdownOutput();
            JSONObject reply = new JSONObject(new String(Store.limited(socket.getInputStream()), StandardCharsets.UTF_8));
            if (reply.has("error")) throw new IOException(reply.getString("error"));
            return reply.getJSONObject("result");
        }
    }

    private static void serve() throws Exception {
        Store.checkDirectory();
        byte[] pinned = digest(TRUSTED_APK);
        LocalServerSocket server = new LocalServerSocket(SOCKET);
        for (;;) {
            try (LocalSocket socket = server.accept()) {
                socket.setSoTimeout(3000);
                if (!authorized(socket.getPeerCredentials().getUid(), pinned)) continue;
                JSONObject reply = new JSONObject();
                try {
                    JSONObject request = new JSONObject(new String(Store.limited(socket.getInputStream()), StandardCharsets.UTF_8));
                    String op = request.getString("op");
                    Config.require(Arrays.asList("get", "status", "put").contains(op), "Unknown operation");
                    reply.put("result", Store.execute(op, request.optString("input")));
                } catch (Exception e) { reply.put("error", message(e)); }
                socket.getOutputStream().write(reply.toString().getBytes(StandardCharsets.UTF_8));
            } catch (Exception e) { android.util.Log.w("fieldnet-config", "Client request closed"); }
        }
    }

    static String message(Exception e) {
        return e.getMessage() == null ? e.getClass().getSimpleName() : e.getMessage();
    }

    public static void main(String[] args) {
        try {
            Config.require(Os.getuid() == 0, "Root Android administrator required");
            Config.require(args.length == 1, "Usage: fieldnetctl init|get|put|status|serve");
            if (args[0].equals("serve")) { serve(); return; }
            String payload = args[0].equals("put") ? new String(Store.limited(System.in), StandardCharsets.UTF_8) : "";
            System.out.println(Store.execute(args[0], payload).toString(2));
        } catch (Exception e) {
            System.err.println(message(e));
            System.exit(1);
        }
    }
}
