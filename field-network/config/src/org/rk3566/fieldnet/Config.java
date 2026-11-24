package org.rk3566.fieldnet;

import android.util.JsonReader;
import android.util.JsonToken;
import java.io.StringReader;
import java.util.HashSet;
import java.util.Set;
import org.json.JSONObject;

final class Config {
    static final String[] KEYS = {"version", "revision", "ethernetInterface", "wifiInterface",
        "fallbackCidr", "hotspotCidr", "hotspotSsid", "dhcpWaitSeconds", "hotspotIdleSeconds",
        "staRetrySeconds", "linkFailureSeconds"};
    static final Object[] DEFAULTS = {1, 1, "eth0", "wlan0", "192.168.137.203/24",
        "192.168.86.1/24", "RK3566-Field", 45, 300, 30, 30};

    static JSONObject defaults() throws Exception {
        JSONObject config = new JSONObject();
        for (int i = 0; i < KEYS.length; i++) config.put(KEYS[i], DEFAULTS[i]);
        return config;
    }

    static JSONObject parse(String json) throws Exception {
        JSONObject config = new JSONObject();
        Set<String> seen = new HashSet<>();
        try (JsonReader in = new JsonReader(new StringReader(json))) {
            in.beginObject();
            while (in.hasNext()) {
                String name = in.nextName();
                int index = java.util.Arrays.asList(KEYS).indexOf(name);
                require(index >= 0 && seen.add(name), "Unknown or duplicate field: " + name);
                if (DEFAULTS[index] instanceof String) {
                    require(in.peek() == JsonToken.STRING, name + " must be text");
                    config.put(name, in.nextString());
                } else {
                    require(in.peek() == JsonToken.NUMBER, name + " must be an integer");
                    String value = in.nextString();
                    require(value.matches("[1-9][0-9]{0,9}"), name + " must be a positive integer");
                    config.put(name, Integer.parseInt(value));
                }
            }
            in.endObject();
            require(in.peek() == JsonToken.END_DOCUMENT && seen.size() == KEYS.length, "Incomplete configuration or trailing data");
        }
        require(config.getInt("version") == 1, "Unsupported configuration version");
        String ethernet = config.getString("ethernetInterface"), wifi = config.getString("wifiInterface");
        require(ethernet.matches("[a-zA-Z][a-zA-Z0-9_.-]{0,14}") && wifi.matches("[a-zA-Z][a-zA-Z0-9_.-]{0,14}")
                && !ethernet.equals(wifi) && !ethernet.equals("lo") && !wifi.equals("lo"), "Invalid interface names");
        String ssid = config.getString("hotspotSsid");
        require(ssid.matches("[A-Za-z0-9_. -]{1,32}") && !ssid.trim().isEmpty(), "Invalid hotspot SSID");
        long[] wired = range(config.getString("fallbackCidr")), ap = range(config.getString("hotspotCidr"));
        require(wired[1] < ap[0] || ap[1] < wired[0], "Configured subnets overlap");
        bounded(config, "dhcpWaitSeconds", 5, 600);
        bounded(config, "hotspotIdleSeconds", 30, 86400);
        bounded(config, "staRetrySeconds", 5, 300);
        bounded(config, "linkFailureSeconds", 5, 600);
        return config;
    }

    private static long[] range(String cidr) {
        String[] parts = cidr.split("/", -1);
        require(parts.length == 2 && parts[1].matches("[1-3][0-9]"), "Invalid IPv4 CIDR");
        int prefix = Integer.parseInt(parts[1]);
        require(prefix >= 16 && prefix <= 30, "Prefix must be /16 through /30");
        String[] octets = parts[0].split("\\.", -1);
        require(octets.length == 4, "CIDR requires four IPv4 octets");
        long ip = 0;
        for (String octet : octets) {
            require(octet.matches("0|[1-9][0-9]{0,2}") && Integer.parseInt(octet) <= 255, "Invalid IPv4 octet");
            ip = ip * 256 + Integer.parseInt(octet);
        }
        require((ip >> 24) == 10 || (ip >> 20) == 0xac1 || (ip >> 16) == 0xc0a8, "Use an RFC1918 private address");
        long hostMask = (1L << (32 - prefix)) - 1, first = ip & ~hostMask, last = ip | hostMask;
        require(ip > first && ip < last, "CIDR must contain a usable host address");
        return new long[]{first, last};
    }

    private static void bounded(JSONObject config, String key, int min, int max) throws Exception {
        int value = config.getInt(key);
        require(value >= min && value <= max, key + " must be in " + min + ".." + max);
    }

    static void require(boolean valid, String message) {
        if (!valid) throw new IllegalArgumentException(message);
    }
}
