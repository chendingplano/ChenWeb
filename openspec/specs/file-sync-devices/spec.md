# file-sync-devices Specification

## Purpose
How a computer running the Cloud File driver signs in through the browser and gets its own key, how requests are authenticated with that key, and how a user lists and removes their devices.
## Requirements
### Requirement: A device signs in through the browser
A driver SHALL sign in by opening the SemOS login in the browser. After the user approves, the server SHALL give the driver a one-time code that expires in 5 minutes and works once, bound to the driver's challenge. The driver SHALL exchange the code and its verifier for a device key.

#### Scenario: Successful sign-in
- **WHEN** a logged-in user approves a device and the driver exchanges the code with the right verifier
- **THEN** the server returns a device key and lists the device under the user's devices

#### Scenario: Reused or expired code
- **WHEN** a code is exchanged a second time, or after 5 minutes, or with the wrong verifier
- **THEN** the server refuses it and issues no key

### Requirement: Device keys are random and kept hashed
A device key SHALL be at least 32 random bytes, shown once, and stored only as a hash. Sync routes SHALL accept it only through a request header, never in a URL, and SHALL treat the caller as the key's user with that user's current roles.

#### Scenario: Key not stored
- **WHEN** the device table is read directly
- **THEN** no key value appears, only its hash

#### Scenario: Roles are current
- **WHEN** a user loses a role after the device signed in
- **THEN** the device's next request is checked with the reduced roles

### Requirement: Devices are listed and can be removed
The Explorer SHALL list the user's devices under Cloud Files → Devices with name, system, last seen and sign-in time, and SHALL let the user remove one. A removed device's key SHALL stop working at once, and its open event stream SHALL end.

#### Scenario: Remove a lost computer
- **WHEN** the user removes a device
- **THEN** that device's next sync request gets 401 and its event stream closes

#### Scenario: Another user's device
- **WHEN** a user asks to remove a device that belongs to someone else
- **THEN** the server refuses and the device is unchanged

### Requirement: Device sign-in and removal are logged
Every sign-in, refused code, key use failure and removal SHALL be logged and recorded in the sync history without the key value.

#### Scenario: Failed key
- **WHEN** a request carries an unknown key
- **THEN** the request is refused with 401 and the log names no key value

