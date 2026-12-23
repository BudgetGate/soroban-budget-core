#![no_std]
//! v2: the same token as v1 (built from OpenZeppelin's `stellar-tokens`, MIT licence), with one
//! deliberate change: `transfer` also records the ledger of each side's last transfer in
//! persistent storage. Every other function is unchanged.
//!
//! This example is not affiliated with or endorsed by OpenZeppelin, and it is not audited.
use soroban_sdk::{
    contract, contractimpl, symbol_short, Address, Env, MuxedAddress, String,
};
use stellar_tokens::fungible::{burnable::FungibleBurnable, Base, FungibleToken};

#[contract]
pub struct Token;

#[contractimpl]
impl Token {
    pub fn __constructor(e: &Env, owner: Address) {
        Base::set_metadata(
            e,
            7,
            String::from_str(e, "Budget Example Token"),
            String::from_str(e, "BET"),
        );
        e.storage().instance().set(&symbol_short!("OWNER"), &owner);
    }

    pub fn mint(e: &Env, to: Address, amount: i128) {
        let owner: Address = e
            .storage()
            .instance()
            .get(&symbol_short!("OWNER"))
            .expect("owner is set by the constructor");
        owner.require_auth();
        Base::mint(e, &to, amount);
    }
}

#[contractimpl(contracttrait)]
impl FungibleToken for Token {
    type ContractType = Base;

    // v2: the deliberate change. Two extra persistent writes on every transfer.
    fn transfer(e: &Env, from: Address, to: MuxedAddress, amount: i128) {
        let to_addr = to.address();
        Self::ContractType::transfer(e, &from, &to, amount);
        let ledger = e.ledger().sequence();
        e.storage().persistent().set(&(symbol_short!("LASTXFER"), from), &ledger);
        e.storage().persistent().set(&(symbol_short!("LASTXFER"), to_addr), &ledger);
    }
}

#[contractimpl(contracttrait)]
impl FungibleBurnable for Token {}
