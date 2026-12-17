// SPDX-License-Identifier: MIT
#pragma once

#include <QJsonArray>
#include <QJsonObject>

namespace RoutingModes {
inline QJsonObject defaults(const QString &mode = "exceptions") {
    QJsonObject result{{"enabled", false}, {"mode", mode}, {"direct_interface", "auto"}, {"rules", QJsonArray{}}};
    if (mode == "adaptive") {
        result["adaptive"] = QJsonObject{{"order", QJsonArray{"auto", "vpn"}}, {"chains", QJsonArray{}},
            {"hours", 24}, {"timeout_ms", 1500}, {"attempts", 1}, {"all_sites", true}, {"persist", true},
            {"retry", true}, {"on_change", false}, {"allow_direct", false}};
    }
    return result;
}

inline QJsonObject settings(QJsonObject policy) {
    policy.remove("mode");
    policy.remove("mode_profiles");
    return policy;
}

inline QJsonObject migrate(QJsonObject policy) {
    if (policy["mode_profiles"].isObject())
        return policy;
    const auto selected = policy["mode"].toString("exceptions");
    QJsonArray ordinaryGroups, adaptiveGroups;
    for (const auto &value : policy["domain_groups"].toArray()) {
        auto &destination = value.toObject()["adaptive_only"].toBool() ? adaptiveGroups : ordinaryGroups;
        destination.append(value);
    }
    QJsonObject profiles;
    if (selected != "exceptions") {
        auto ordinary = settings(policy);
        ordinary.remove("adaptive");
        ordinary["domain_groups"] = ordinaryGroups;
        profiles["exceptions"] = ordinary;
    }
    if (selected != "adaptive") {
        if (policy["adaptive"].isObject() || !adaptiveGroups.isEmpty()) {
            auto adaptive = settings(defaults("adaptive"));
            if (policy["adaptive"].isObject())
                adaptive["adaptive"] = policy["adaptive"];
            adaptive["domain_groups"] = adaptiveGroups;
            profiles["adaptive"] = adaptive;
        }
        policy.remove("adaptive");
        if (policy.contains("domain_groups"))
            policy["domain_groups"] = ordinaryGroups;
    }
    if (!profiles.isEmpty())
        policy["mode_profiles"] = profiles;
    return policy;
}

inline QJsonObject select(QJsonObject policy, const QString &mode) {
    policy = migrate(policy);
    const auto previous = policy["mode"].toString("exceptions");
    if (previous == mode)
        return policy;
    auto profiles = policy["mode_profiles"].toObject();
    auto next = profiles.take(mode).toObject();
    profiles[previous] = settings(policy);
    if (next.isEmpty())
        next = defaults(mode);
    next["mode"] = mode;
    next["mode_profiles"] = profiles;
    return next;
}
}
