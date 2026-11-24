#include "policy.hpp"
#include <algorithm>
#include <charconv>
#include <cctype>
#include <map>
#include <set>
namespace {
bool number(const std::string& s, unsigned& n) {
    auto end = s.data() + s.size();
    auto r = std::from_chars(s.data(), end, n);
    return r.ec == std::errc{} && r.ptr == end && !s.empty();
}
struct Value { std::string text; bool quoted; };
struct Reader {
    const std::string& s;
    size_t i = 0;
    void ws() { while (i < s.size() && std::isspace(static_cast<unsigned char>(s[i]))) ++i; }
    bool take(char c) { ws(); if (i == s.size() || s[i] != c) return false; ++i; return true; }
    bool quoted(std::string& out) {
        if (!take('"')) return false;
        while (i < s.size() && s[i] != '"') {
            char c = s[i++];
            if (c == '\\' && i < s.size() && s[i] == '/') c=s[i++];
            if (c < 32 || c > 126 || c == '\\') return false;
            out.push_back(c);
        }
        return take('"');
    }
    bool object(std::map<std::string,Value>& fields) {
        if (!take('{')) return false;
        do {
            std::string key; Value v{};
            if (!quoted(key) || !take(':')) return false;
            ws();
            if (i < s.size() && s[i] == '"') { v.quoted = true; if (!quoted(v.text)) return false; }
            else {
                while (i < s.size() && s[i] >= '0' && s[i] <= '9') v.text += s[i++];
                if (v.text.empty() || (v.text.size() > 1 && v.text[0] == '0')) return false;
            }
            if (!fields.emplace(key,v).second) return false;
        } while (take(','));
        if (!take('}')) return false;
        ws(); return i == s.size();
    }
};
bool hostPrefix(const std::string& s, Prefix& p) {
    if (!parsePrefix(s,p) || p.bits < 16 || p.bits > 30) return false;
    bool priv = (p.ip >> 24) == 10 || (p.ip >> 20) == 0xac1 || (p.ip >> 16) == 0xc0a8;
    return priv && (p.ip & ~p.mask) != 0 && (p.ip | p.mask) != UINT32_MAX;
}
}
bool parsePrefix(const std::string& s, Prefix& out) {
    size_t pos = 0;
    uint32_t ip = 0;
    for (int oct = 0; oct < 4; ++oct) {
        size_t end = oct == 3 ? s.find('/',pos) : s.find('.',pos);
        if (end == std::string::npos) return false;
        unsigned n;
        auto part = s.substr(pos,end-pos);
        if (!number(part,n) || n > 255 || (part.size()>1 && part[0]=='0')) return false;
        ip = ip * 256 + n; pos = end + 1;
    }
    unsigned bits;
    if (!number(s.substr(pos),bits) || bits > 32) return false;
    out = { ip, bits ? UINT32_MAX << (32 - bits) : 0u, bits }; return true;
}
bool parseConfig(const std::string& s, Config& out) {
    Config c; std::map<std::string,Value> f;
    if (s.size() > 8192 || !Reader{s}.object(f) || f.size() != 11) return false;
    auto integer = [&](const char* key, int lo, int hi, int& dest) {
        auto it=f.find(key); unsigned n;
        if (it==f.end() || it->second.quoted || !number(it->second.text,n) ||
            n<unsigned(lo) || n>unsigned(hi)) return false;
        dest=static_cast<int>(n); return true;
    };
    auto str = [&](const char* key,std::string& dest) {
        auto it=f.find(key); if(it==f.end() || !it->second.quoted) return false;
        dest=it->second.text; return true;
    };
    int version;
    if (!integer("version",1,1,version) || !integer("revision",1,2147483647,c.revision) ||
        !integer("dhcpWaitSeconds",5,600,c.wait) || !integer("hotspotIdleSeconds",30,86400,c.idle) ||
        !integer("staRetrySeconds",5,300,c.retry) || !integer("linkFailureSeconds",5,600,c.failure) ||
        !str("ethernetInterface",c.eth) || !str("wifiInterface",c.wifi) ||
        !str("fallbackCidr",c.fallback) || !str("hotspotCidr",c.apCidr) || !str("hotspotSsid",c.ssid)) return false;
    auto validName = [](const std::string& v, bool ssid) {
        return !v.empty() && v.size() <= (ssid ? 32u : 15u) && std::all_of(v.begin(),v.end(),[&](unsigned char ch){
            return std::isalnum(ch) || ch=='_' || ch=='-' || ch=='.' || (ssid && ch==' '); });
    };
    Prefix a{},b{};
    if (!validName(c.eth,false) || !validName(c.wifi,false) || c.eth == c.wifi || !validName(c.ssid,true) ||
        !std::isalpha(static_cast<unsigned char>(c.eth[0])) || !std::isalpha(static_cast<unsigned char>(c.wifi[0])) ||
        c.eth=="lo" || c.wifi=="lo" || c.ssid.find_first_not_of(' ')==std::string::npos ||
        !hostPrefix(c.fallback,a) || !hostPrefix(c.apCidr,b) || a.overlaps(b)) return false;
    out=c; return true;
}
