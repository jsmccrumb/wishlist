Feature: Wishlist End-to-End Lifecycle
  As a gift giver and wish list owner
  I want to manage wish lists, invite shoppers, add gifts to my cart, and track bought and wrapped items
  So that gift coordination works without spoiling surprises

  # @spec E2E-001, E2E-002, E2E-008
  Scenario: First user is admin, pending users are restricted, and admin approval refreshes badge on focus
    Given the first user signs up as Admin
    When a second user "PendingUser" signs up
    Then "PendingUser" can add items to their own list but cannot share or view Shopping
    When the Admin window regains focus
    Then the Admin pending badge shows "1"
    When the Admin approves "PendingUser" on the admin approval page
    Then the Admin pending badge clears and "PendingUser" can access Shopping and sharing

  # @spec E2E-001, E2E-002, E2E-003
  Scenario: Invite redemption redirects through signup and lands on the invited list after approval
    Given Alice has signed up and owns a wish list
    When signed-out Bob visits Alice's invite link
    Then Bob is redirected to the login page preserving the invite destination
    When Bob navigates to sign up and registers as "Bob"
    Then Bob sees the pending approval restriction until Admin approves him
    When Bob revisits Alice's invite link after approval
    Then Bob lands directly on Alice's wish list

  # @spec E2E-004
  Scenario: Role blindness, OOB cart swap, and concurrent cart contention
    Given Alice owns a wish list with item "Espresso Machine" of quantity 1
    And Bob and Carol both view Alice's wish list
    When Bob adds "Espresso Machine" to his cart
    Then "Espresso Machine" moves to Bob's "In Your Cart" drawer
    And Alice refreshes her list and sees no cart status or shopper identity
    When Carol clicks Add to Cart on her stale "Espresso Machine" card
    Then Carol sees the toast "Already in someone else's cart" and the card disappears

  # @spec E2E-005
  Scenario: Inline notes update badge and owner soft-delete lifecycle
    Given Alice owns a wish list with item "Wool Scarf" with notes "Navy blue"
    And Bob has "Wool Scarf" in his cart
    When Alice edits the notes of "Wool Scarf" inline to "Forest green"
    And Bob refreshes Alice's wish list
    Then Bob sees the "Notes updated since you added this" badge on "Wool Scarf"
    When Alice removes "Wool Scarf" from her list
    And Bob refreshes Alice's wish list
    Then Bob sees the "Removed by owner" badge on "Wool Scarf"
    When Bob removes "Wool Scarf" from his cart
    Then "Wool Scarf" is hidden from both Bob and Alice

  # @spec E2E-006, E2E-007
  Scenario: Multi-quantity cart, bought and wrapped states, website theme gear, collapsible shopping lists, and revoked-link blocking
    Given Alice owns a wish list with "Coffee Mug" of quantity 2 and "Board Game" of quantity 1
    And Bob and Carol both view Alice's wish list
    When Bob adds "Coffee Mug" and "Board Game" to his cart
    And Carol refreshes Alice's wish list
    Then Carol still sees "Coffee Mug" with 1 remaining slot
    When Carol adds "Coffee Mug" to her cart
    Then "Coffee Mug" disappears from Carol's available items
    When Bob opens Shopping and marks "Board Game" as Bought and then Wrapped
    And Bob collapses Alice in All Shared Lists and refreshes Shopping
    Then Alice remains collapsed in All Shared Lists
    When Alice changes her website theme to "festive" via the settings gear, revokes Bob's access, disables and re-enables invites
    Then Bob sees "This link is expired, ask for a new one" when clicking the revoked invite link
    And Bob sees "Access revoked" on "Board Game" in Shopping while "Coffee Mug" is released
    When Alice regenerates the invite link
    Then Bob can rejoin using Alice's new invite link
    When Alice creates a new private recipient list "Kids List"
    Then "Kids List" is created as private without claim indicators
