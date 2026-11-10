# Android Sysmon

**A lightweight system monitoring and security telemetry agent for Android headless servers.**

Android Sysmon is an experimental monitoring agent designed to bring Sysmon-inspired observability to Android devices running as headless servers.

The project aims to collect system performance metrics, monitor process activity, observe network interfaces, track filesystem changes, and detect suspicious behavior through a lightweight event-based architecture.

The primary target environment is an unrooted Android device running Termux.

> **Project Status:** Documentation and planning phase  
> **Current Version:** 0.1.0  
> **Development Stage:** Pre-implementation

---

## 1. Project Overview

Android devices are increasingly used as lightweight servers for automation, self-hosted services, remote access, and experimental infrastructure.

However, Android does not provide the same level of system observability commonly available on traditional Linux servers.

Android Sysmon aims to address this by providing a centralized monitoring agent that collects available system telemetry and converts it into structured events.

The project takes inspiration from Microsoft Sysmon's event-based monitoring approach, adapted to the constraints of Android and Termux.

### Primary Objectives

- Monitor Android system resource utilization.
    
- Observe available process activity.
    
- Collect network interface statistics.
    
- Monitor selected filesystem paths.
    
- Detect potentially suspicious activity using configurable rules.
    
- Store telemetry locally for historical analysis.
    
- Expose monitoring data through a secured REST API.
    
- Operate as a persistent background service.
    

## 2. Planned Features

|Component|Description|Priority|
|---|---|---|
|Host Monitoring|CPU, memory, uptime, storage|P0|
|Process Monitoring|Visible process inventory and changes|P0|
|Network Monitoring|Interface statistics and traffic counters|P1|
|Filesystem Monitoring|Selected file and directory changes|P1|
|Event Pipeline|Structured telemetry events|P0|
|Local Storage|SQLite-based event persistence|P0|
|Detection Engine|Rule-based anomaly detection|P1|
|REST API|Remote telemetry access|P1|
|Background Service|Persistent execution through Termux|P0|

All features are planned. Their actual availability depends on implementation and Android platform restrictions.

## 3. Architecture Overview

Android Sysmon follows a modular monolithic architecture.

```
                  Android Device
                 ┌─────────────────────┐
                 │       Termux        │
                 │                     │
                 │  ┌───────────────┐  │
                 │  │  Sysmon Agent │  │
                 │  └───────┬───────┘  │
                 │          │          │
                 │  ┌───────▼───────┐  │
                 │  │  Collectors   │  │
                 │  │               │  │
                 │  │ Host          │  │
                 │  │ Process       │  │
                 │  │ Network       │  │
                 │  │ Filesystem    │  │
                 │  └───────┬───────┘  │
                 │          │          │
                 │  ┌───────▼───────┐  │
                 │  │ Event Pipeline│  │
                 │  └───────┬───────┘  │
                 │          │          │
                 │  ┌───────▼───────┐  │
                 │  │ Detection     │  │
                 │  │ Engine        │  │
                 │  └───────┬───────┘  │
                 │          │          │
                 │  ┌───────▼───────┐  │
                 │  │ SQLite Storage│  │
                 │  └───────────────┘  │
                 │          │          │
                 │  ┌───────▼───────┐  │
                 │  │ REST API      │  │
                 │  └───────────────┘  │
                 └─────────────────────┘
                            │
                       Tailscale
                            │
                  Remote Monitoring
```

### Technology Stack

|Layer|Technology|
|---|---|
|Programming Language|Go|
|Runtime Environment|Termux|
|System Telemetry|`/proc`, `/sys` (Termux UID), Shizuku `rish` (lintas-UID), Termux API|
|Event Storage|SQLite|
|Configuration|YAML|
|Logging|Go `log/slog`|
|REST API|Go `net/http`|
|Background Service|Termux Services / runit|
|Remote Access|Tailscale|

## 4. Design Principles

Android Sysmon follows these principles:

1. **Least Privilege:** Operate without root access wherever possible.
    
2. **Lightweight:** Minimize CPU, memory, and storage consumption.
    
3. **Event-Driven:** Represent relevant system activity as structured events.
    
4. **Modular:** Keep collectors, detection, storage, and API components independent.
    
5. **Secure by Default:** Restrict API access and avoid unnecessary system privileges.
    
6. **Observable:** Provide logs, health status, and diagnostic information.
    
7. **Honest Visibility:** Clearly distinguish unavailable telemetry from zero-valued telemetry.
    

## 5. Project Structure

The following structure represents the planned repository layout.

```
android-sysmon/
│
├── cmd/
│   └── sysmon/
│       └── main.go
│
├── internal/
│   ├── agent/
│   ├── collector/
│   │   ├── host/
│   │   ├── process/
│   │   ├── network/
│   │   ├── filesystem/
│   │   └── android/
│   ├── pipeline/
│   ├── detection/
│   ├── storage/
│   ├── api/
│   ├── config/
│   └── logger/
│
├── configs/
│   └── sysmon.yaml
│
├── scripts/
│
├── deployments/
│   └── runit/
│
├── tests/
│   ├── integration/
│   └── fixtures/
│
├── docs/
│   ├── PRD.md
│   ├── TDD.md
│   ├── SRS.md
│   ├── THREAT_MODEL.md
│   ├── IMPLEMENTATION_PLAN.md
│   ├── TEST_PLAN.md
│   ├── API_REFERENCE.md
│   └── CHANGELOG.md
│
├── go.mod
├── go.sum
├── README.md
└── LICENSE
```

## 6. Documentation

Project documentation is maintained in the `docs/` directory.

|Document|Description|
|---|---|
|[PRD](docs/PRD.md)|Product requirements and scope|
|[TDD](docs/TDD.md)|Technical architecture and design|
|[SRS](docs/SRS.md)|Detailed software requirements|
|[Threat Model](docs/THREAT_MODEL.md)|Security risks and mitigations|
|[Implementation Plan](docs/IMPLEMENTATION_PLAN.md)|Development phases and milestones|
|[Test Plan](docs/TEST_PLAN.md)|Testing strategy and acceptance criteria|
|[API Reference](docs/API_REFERENCE.md)|REST API contract|
|[Changelog](docs/CHANGELOG.md)|Project change history|

## 7. Development Roadmap

Development is divided into incremental milestones.

|Phase|Milestone|Status|
|---|---|---|
|0|Project Initialization|Planned|
|1|Core Agent|Planned|
|2|Host Monitoring|Planned|
|3|Process Monitoring|Planned|
|4|Network Monitoring|Planned|
|5|Filesystem Monitoring|Planned|
|6|SQLite Storage|Planned|
|7|Detection Engine|Planned|
|8|REST API|Planned|
|9|Background Service Integration|Planned|
|10|Testing and Optimization|Planned|

Refer to [IMPLEMENTATION_PLAN.md](docs/IMPLEMENTATION_PLAN.md) for detailed tasks and dependencies.

## 8. Platform Limitations

Android Sysmon is designed for an unrooted Android environment.

This introduces several limitations:

- Process visibility is restricted by Android's application sandbox and Linux UID permissions.
    
- Some `/proc` and `/sys` information may be inaccessible.
    
- Network connection visibility may be restricted.
    
- Filesystem monitoring is limited to accessible paths.
    
- Android background execution policies may affect service availability.
    
- Some telemetry requires optional Termux API capabilities.
    

The project does not claim to provide complete system-level visibility or replace a privileged Linux EDR solution.

Unavailable telemetry must be reported explicitly rather than represented as a valid zero value.

## 9. Security Considerations

Security is a core part of the design.

- REST API binds to localhost by default.
    
- API authentication uses a Bearer Token.
    
- Remote access should be provided through a trusted private network such as Tailscale.
    
- API tokens must not be stored in source code or committed configuration files.
    
- The agent must not execute arbitrary shell commands through API requests.
    
- File monitoring must enforce configured path restrictions.
    
- Telemetry collection must respect Android permission boundaries.
    

See [THREAT_MODEL.md](docs/THREAT_MODEL.md) for the complete threat analysis.

## 10. Development Guidelines

Implementation must follow the specifications in this repository.

Before implementing a component:

1. Read the relevant requirements in `SRS.md`.
    
2. Review the architecture in `TDD.md`.
    
3. Check dependencies in `IMPLEMENTATION_PLAN.md`.
    
4. Implement one milestone at a time.
    
5. Add tests for the implemented functionality.
    
6. Update documentation when technical decisions change.
    
7. Record meaningful changes in `CHANGELOG.md`.
    

An AI coding agent working on this repository must not silently change the architecture, API contract, or security boundaries.

If a technical limitation requires a design change, it must document the reason and update all affected specifications.

## 11. Current Status

<details>  
<summary>Documentation baseline: v0.1.0</summary>

The initial planning documentation has been established.

- Product requirements documented.
    
- Technical architecture documented.
    
- Software requirements documented.
    
- Threat model documented.
    
- Implementation roadmap documented.
    
- Test strategy documented.
    
- REST API contract documented.
    
- Changelog established.
    

The software implementation has not yet been completed.

</details>

## 12. License

License has not yet been selected.

A license must be added before public distribution.

---

**Android Sysmon**  
_System observability and security telemetry for Android headless infrastructure._