package org.rk3566.fieldnet;

import android.system.Os;
import android.system.OsConstants;
import android.system.StructStat;
import java.io.*;
import java.nio.channels.FileLock;
import java.nio.charset.StandardCharsets;
import org.json.JSONObject;

final class Store {
    static final File DIR = new File("/data/vendor/field-network");
    private static final File CONFIG = new File(DIR, "config.json");
    static final int MAX = 16384;

    static byte[] limited(InputStream stream) throws IOException {
        ByteArrayOutputStream result = new ByteArrayOutputStream();
        byte[] buffer = new byte[2048];
        int n;
        while ((n = stream.read(buffer)) != -1) {
            if (result.size() + n > MAX) throw new IOException("Document exceeds size limit");
            result.write(buffer, 0, n);
        }
        return result.toByteArray();
    }

    static String read(File file) throws Exception {
        try (InputStream stream = new FileInputStream(file)) {
            return new String(limited(stream), StandardCharsets.UTF_8);
        }
    }

    static void checkDirectory() throws Exception {
        StructStat st = Os.lstat(DIR.getPath());
        Config.require(OsConstants.S_ISDIR(st.st_mode) && st.st_uid == 0 && (st.st_mode & 077) == 0,
                "Configuration directory must be root-owned and mode 0700");
    }

    private static void atomic(File target, String value) throws Exception {
        File temp = File.createTempFile(".config-", ".tmp", DIR);
        try {
            Os.chmod(temp.getPath(), 0600);
            try (FileOutputStream out = new FileOutputStream(temp)) {
                out.write((value + "\n").getBytes(StandardCharsets.UTF_8));
                out.getFD().sync();
            }
            Os.rename(temp.getPath(), target.getPath());
            FileDescriptor dir = Os.open(DIR.getPath(), OsConstants.O_RDONLY, 0);
            try { Os.fsync(dir); } finally { Os.close(dir); }
        } finally { temp.delete(); }
    }

    static JSONObject execute(String op, String input) throws Exception {
        checkDirectory();
        if (op.equals("status")) return new JSONObject(read(new File(DIR, "status.json")));
        if (op.equals("get")) return Config.parse(read(CONFIG));
        try (RandomAccessFile lock = new RandomAccessFile(new File(DIR, ".config.lock"), "rw");
             FileLock held = lock.getChannel().lock()) {
            if (op.equals("init")) {
                if (!CONFIG.exists()) atomic(CONFIG, Config.defaults().toString());
                return Config.parse(read(CONFIG));
            }
            Config.require(op.equals("put"), "Unknown operation");
            JSONObject next = Config.parse(input);
            JSONObject current = Config.parse(read(CONFIG));
            int revision = current.getInt("revision");
            Config.require(next.getInt("revision") == revision, "Revision conflict; reload current configuration");
            Config.require(revision < Integer.MAX_VALUE, "Revision counter exhausted");
            next.put("revision", revision + 1);
            atomic(new File(DIR, "config.previous.json"), current.toString());
            atomic(CONFIG, next.toString());
            return next;
        }
    }
}
