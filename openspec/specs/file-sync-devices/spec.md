# file-sync-devices Specification

## Purpose
How a computer running the Cloud File driver signs in through the browser and gets its own key, how requests are authenticated with that key, and how a user lists and removes their devices.
## Requirements
### Requirement: A device signs in through the browser
A driver SHALL sign in by opening the SemOS login in the browser. After the user approves, the server SHALL give the driver a one-time code that expires in 5 minutes and works once, bound to the driver's challenge. The driver SHALL exchange the code and its verifier for a device key. The code SHALL reach the driver in one of two ways: by sending the browser to the driver's local port with the driver's state, or, in code mode (no port and no state), by showing the code on the approve page for the user to copy into the driver. A user who is not signed in SHALL be sent to the login page and brought back to the approve page afterwards; the return address SHALL be accepted only for same-site paths.

#### Scenario: Successful sign-in
- **WHEN** a logged-in user approves a device and the driver exchanges the code with the right verifier
- **THEN** the server returns a device key and lists the device under the user's devices

#### Scenario: Reused or expired code
- **WHEN** a code is exchanged a second time, or after 5 minutes, or with the wrong verifier
- **THEN** the server refuses it and issues no key

#### Scenario: Code mode
- **WHEN** a logged-in user opens the authorize page in code mode with a valid challenge and approves
- **THEN** the page shows the one-time code with a Copy button and no redirect happens, and the code is accepted only with the verifier matching that challenge

#### Scenario: Not signed in yet
- **WHEN** a user who is not signed in opens the authorize page
- **THEN** they sign in on the login page and come back to the same approve page

#### Scenario: Foreign return address
- **WHEN** the login page is given a return address on another site
- **THEN** it ignores it and goes to the usual start page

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

### Requirement: A device signs in with email and password from a terminal
`POST /api/v1/sync/login {identifier, password, device_name, os}` SHALL check the email and password with the identity service, end the identity service's session at once, and answer a device key as the code exchange does. It SHALL answer one refusal for every failure, SHALL limit failed attempts per email and per client address (5 in 15 minutes, then 429), and SHALL log and record every attempt without the password.

#### Scenario: Correct password
- **WHEN** a driver sends a correct email and password
- **THEN** the server answers a device key, the device is listed under the user's devices, and no identity-service session remains

#### Scenario: Wrong password or unknown email
- **WHEN** the password is wrong or the email is unknown
- **THEN** the server answers the same 401 refusal for both, and the attempt is logged without the password

#### Scenario: Guessing
- **WHEN** a sixth wrong password for the same email arrives within 15 minutes
- **THEN** the server answers 429 without asking the identity service

### Requirement: A device can remove itself
`DELETE /api/v1/sync/device` with a device key SHALL remove that device, as removal in the Explorer does: its key stops working at once, its event stream ends, and the history records `device_removed`. A device SHALL not be able to remove any other device.

#### Scenario: Sign out from the driver
- **WHEN** a driver calls `DELETE /api/v1/sync/device` with its key
- **THEN** the device disappears from the user's Devices list and the key gets 401 afterwards

