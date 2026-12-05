Feature: Keeping automation out of an automation area while a person enters
  A supervisor asks for an area of the layout to be kept free of automation. The restriction refuses new work for the
  area at once, asks the legs that have not picked up to cancel, and is cleared for entry only when the AMR fleet's
  own fact says the area is closed. It is not a safety function. The AMR fleet and the AS/RS are the memory fakes and
  the fleet's facts are fed to the use cases the way the Kafka consumer feeds them.

  Background:
    Given the layout with automation area "RACK_FACE"

  Scenario: Keeping automation out of the rack face while a person enters
    Given container "TOTE-1" is stored in the AS/RS
    When the WES requests "TOTE-1" from "WH1-AUTO-ASRS-ASRS1-00-00-S" to "ST1" for "PICK" as "rq-1"
    And the AS/RS presents "TOTE-1" at port "OUT1" with scan "READ"
    And the dispatcher runs
    When a supervisor requests area "RACK_FACE" restricted for "maintenance inside the rack face" as "ar-1"
    Then the leg of "rq-1" is asked to cancel
    And "AreaRestricted" is published for area "RACK_FACE"
    When the fleet cancels the leg of "rq-1"
    Then transport "rq-1" failed "CANCELLED"
    When the WES requests "TOTE-2" from "WH1-AUTO-ASRS-ASRS1-00-00-S" to "ST1" for "PICK" as "rq-2"
    Then request "rq-2" is rejected "DESTINATION_UNREACHABLE"
    When the restriction tick runs
    Then the fleet was asked to close area "RACK_FACE" under key "close-area-ar-1-1"
    When the fleet reports area "RACK_FACE" closed
    Then "AreaClearedForEntry" is published for area "RACK_FACE"
    When a supervisor asks to lift restriction "ar-1"
    And the restriction tick runs
    Then the fleet was asked to reopen area "RACK_FACE" under key "reopen-area-ar-1"
    And the fleet was asked to reopen closure "ar-1-1"
    When the fleet reports area "RACK_FACE" reopened
    Then "AreaRestrictionLifted" is published for area "RACK_FACE"
    Given container "TOTE-3" is stored in the AS/RS
    When the WES requests "TOTE-3" from "WH1-AUTO-ASRS-ASRS1-00-00-S" to "ST1" for "PICK" as "rq-3"
    Then transport "rq-3" is "IN_PROGRESS"
    And no event names a robot, a node, a rack position or a leg

  Scenario: A leg that waited inside a restricted area is not timed out when the restriction is lifted
    Given container "TOTE-1" is stored in the AS/RS
    When the WES requests "TOTE-1" from "WH1-AUTO-ASRS-ASRS1-00-00-S" to "ST1" for "PICK" as "rq-1"
    And the AS/RS presents "TOTE-1" at port "OUT1" with scan "READ"
    And the dispatcher runs
    And a robot picks up "TOTE-1"
    And a supervisor requests area "RACK_FACE" restricted for "maintenance inside the rack face" as "ar-1"
    And the restriction tick runs
    And the fleet reports area "RACK_FACE" closed
    And 30 minutes pass
    And the leg timeout check runs
    Then transport "rq-1" is "IN_PROGRESS"
    When a supervisor asks to lift restriction "ar-1"
    And the restriction tick runs
    And the fleet reports area "RACK_FACE" reopened
    And the leg timeout check runs
    Then transport "rq-1" is "IN_PROGRESS"
    When 14 minutes pass
    And the leg timeout check runs
    Then transport "rq-1" is "IN_PROGRESS"
    When a robot delivers "TOTE-1" to "ST1"
    Then transport "rq-1" is "COMPLETED"

  Scenario: A lift that never reached the producer ends after the close deadline
    When a supervisor requests area "RACK_FACE" restricted for "maintenance inside the rack face" as "ar-1"
    And a supervisor asks to lift restriction "ar-1"
    And the fleet answers the next 3 calls 404 "closure-not-found"
    And the restriction tick runs
    Then restriction "ar-1" is "LIFTING"
    When 55 seconds pass
    And the restriction tick runs
    Then restriction "ar-1" is "LIFTING"
    And "AreaRestrictionLifted" is not published for area "RACK_FACE"
    When 5 seconds pass
    And the restriction tick runs
    Then restriction "ar-1" is "LIFTED"
    And "AreaRestrictionLifted" is published for area "RACK_FACE"
